package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/onurbalmeida/k8s-cleanup/internal/engine"
	"github.com/onurbalmeida/k8s-cleanup/internal/notify"
	"github.com/spf13/viper"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// cluster returns n failed pods; p0 is the oldest.
func cluster(n int) *fake.Clientset {
	var objs []runtime.Object
	for i := 0; i < n; i++ {
		start := metav1.NewTime(time.Now().Add(-time.Duration(100-i) * time.Hour))
		objs = append(objs, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("p%d", i), Namespace: "test"},
			Status:     corev1.PodStatus{Phase: corev1.PodFailed, StartTime: &start},
		})
	}
	return fake.NewSimpleClientset(objs...)
}

func options(mod func(*runOptions)) runOptions {
	o := runOptions{
		engine: engine.Config{
			OlderThan: time.Hour, Kinds: []string{"pod"}, Namespaces: []string{"test"}, IncludeFailed: true,
		},
		concurrency: 3,
		output:      "text",
	}
	if mod != nil {
		mod(&o)
	}
	return o
}

func remaining(t *testing.T, c *fake.Clientset) []string {
	t.Helper()
	l, err := c.CoreV1().Pods("test").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, p := range l.Items {
		names = append(names, p.Name)
	}
	return names
}

func Test_ExitCodes(t *testing.T) {
	onChanges := func(dry bool) func(*runOptions) {
		return func(o *runOptions) { o.exitNonZeroOnChanges, o.dryRun = true, dry }
	}
	for name, tc := range map[string]struct {
		pods      int
		mod       func(*runOptions)
		deleteErr error
		want      int
		left      int
	}{
		"real run succeeds":        {pods: 3, want: 0},
		"real run, flag set":       {pods: 3, mod: onChanges(false), want: 2},
		"dry-run":                  {pods: 3, mod: func(o *runOptions) { o.dryRun = true }, want: 0, left: 3},
		"dry-run, flag set":        {pods: 3, mod: onChanges(true), want: 2, left: 3},
		"nothing to do, flag set":  {pods: 0, mod: onChanges(false), want: 0},
		"delete errors beat flags": {pods: 3, mod: onChanges(false), deleteErr: errors.New("boom"), want: 3, left: 3},
	} {
		t.Run(name, func(t *testing.T) {
			c := cluster(tc.pods)
			if tc.deleteErr != nil {
				c.PrependReactor("delete", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, tc.deleteErr
				})
			}
			code, err := runCleanup(context.Background(), c, options(tc.mod), io.Discard)
			if err != nil || code != tc.want {
				t.Fatalf("code=%d err=%v, want %d", code, err, tc.want)
			}
			if got := remaining(t, c); len(got) != tc.left {
				t.Fatalf("remaining pods %v, want %d", got, tc.left)
			}
		})
	}
}

func Test_MaxDeletions_DeletesOldest(t *testing.T) {
	c := cluster(5)
	if code, err := runCleanup(context.Background(), c, options(func(o *runOptions) { o.maxDeletions = 3 }), io.Discard); err != nil || code != 0 {
		t.Fatal(code, err)
	}
	if got := remaining(t, c); fmt.Sprint(got) != "[p3 p4]" {
		t.Fatalf("remaining %v", got)
	}
}

func Test_AlreadyGone_IsNotAnError(t *testing.T) {
	c := cluster(2)
	var once bool
	c.PrependReactor("delete", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if !once { // the pod vanishes right before our delete
			once = true
			d := a.(k8stesting.DeleteAction)
			_ = c.Tracker().Delete(d.GetResource(), d.GetNamespace(), d.GetName())
		}
		return false, nil, nil
	})
	var out bytes.Buffer
	code, err := runCleanup(context.Background(), c, options(func(o *runOptions) { o.output, o.concurrency = "json", 1 }), &out)
	if err != nil || code != 0 {
		t.Fatal(code, err)
	}
	var recs []cleanupRecord
	if err := json.Unmarshal(out.Bytes(), &recs); err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || !recs[0].AlreadyGone || recs[0].Deleted || !recs[1].Deleted {
		t.Fatalf("%+v", recs)
	}
}

func Test_Interrupted(t *testing.T) {
	c := cluster(5)
	ctx, cancel := context.WithCancel(context.Background())
	c.PrependReactor("delete", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		cancel()
		return false, nil, nil
	})
	code, err := runCleanup(ctx, c, options(func(o *runOptions) { o.concurrency = 1 }), io.Discard)
	if code != 3 || !errors.Is(err, context.Canceled) {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if got := remaining(t, c); len(got) == 0 {
		t.Fatal("kept deleting after cancellation")
	}
}

func Test_Webhook_ScanFailureIsReported_And_WebhookFailureIsNot(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	hook := func(o *runOptions) { o.webhook = notify.Webhook{URL: srv.URL, Format: "json", On: "changes"} }

	if code, err := runCleanup(context.Background(), cluster(1), options(hook), io.Discard); code != 0 || err != nil {
		t.Fatalf("webhook failure changed the result: %d %v", code, err)
	}

	c := cluster(1)
	c.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("forbidden")
	})
	if code, err := runCleanup(context.Background(), c, options(hook), io.Discard); code != 3 || err == nil {
		t.Fatal(code, err)
	}
	if !bytes.Contains(body, []byte("forbidden")) {
		t.Fatalf("scan error not in payload: %s", body)
	}
}

func Test_EmptyJSON_And_Audit(t *testing.T) {
	var out bytes.Buffer
	if _, err := runCleanup(context.Background(), cluster(0), options(func(o *runOptions) { o.output = "json" }), &out); err != nil || out.String() != "[]\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
	path := filepath.Join(t.TempDir(), "audit.ndjson")
	if _, err := runCleanup(context.Background(), cluster(4), options(func(o *runOptions) { o.auditFile = path }), io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Count(data, []byte("\n")) != 4 {
		t.Fatalf("audit: %v\n%s", err, data)
	}
}

func Test_LoadOptions(t *testing.T) {
	set := func(t *testing.T, kv map[string]any) {
		for k, v := range kv {
			old := viper.Get(k)
			viper.Set(k, v)
			t.Cleanup(func() { viper.Set(k, old) })
		}
	}
	t.Run("defaults and overrides", func(t *testing.T) {
		t.Setenv("K8S_CLEANUP_WEBHOOK_URL", "https://hooks.example/x")
		set(t, map[string]any{"olderThan": "7d", "failedOlderThan": "2w"})
		o, err := loadOptions()
		if err != nil {
			t.Fatal(err)
		}
		if !o.dryRun || o.engine.OlderThan != 168*time.Hour || *o.engine.FailedOlderThan != 336*time.Hour ||
			o.engine.CompletedOlderThan != nil || o.webhook.URL != "https://hooks.example/x" || o.webhook.On != "changes" {
			t.Fatalf("%+v", o)
		}
	})
	for k, v := range map[string]any{
		"olderThan": "soon", "evictedOlderThan": "-1h", "kinds": []string{"pvc"},
		"output": "xml", "maxDeletions": -1, "webhookOn": "never",
	} {
		t.Run("rejects "+k, func(t *testing.T) {
			set(t, map[string]any{k: v})
			if _, err := loadOptions(); err == nil {
				t.Fatal("want error")
			}
		})
	}
}
