package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/onurbalmeida/k8s-cleanup/internal/report"
)

func summary(deleted, errs int) *report.Summary {
	s := report.New(false)
	s.Update("pod", "Failed", func(c *report.Counts) {
		c.Candidates, c.Deleted, c.Errors = deleted+errs, deleted, errs
	})
	return s
}

func TestSend_Formats(t *testing.T) {
	for format, want := range map[string]string{
		"json":  `"deleted":2`,
		"slack": `{"text":"k8s-cleanup: 2 deleted`,
	} {
		var body, ctype string
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			body, ctype = string(b), r.Header.Get("Content-Type")
		}))
		err := Webhook{URL: srv.URL, Format: format}.Send(context.Background(), "v1", summary(2, 0))
		srv.Close()
		if err != nil || ctype != "application/json" || !strings.Contains(body, want) {
			t.Errorf("%s: err=%v ctype=%q body=%s", format, err, ctype, body)
		}
	}
}

func TestSend_ErrorsDoNotLeakURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere/s3cret", http.StatusTemporaryRedirect)
	}))
	url := srv.URL + "/s3cret"
	err := Webhook{URL: url, Format: "json"}.Send(context.Background(), "v1", summary(1, 0))
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("redirect: %v", err)
	}
	srv.Close()
	err = Webhook{URL: url, Format: "json"}.Send(context.Background(), "v1", summary(1, 0))
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("refused: %v", err)
	}
}

func TestShouldSend(t *testing.T) {
	none, changed, failed := summary(0, 0), summary(1, 0), summary(0, 1)
	for on, want := range map[string][3]bool{
		"always": {true, true, true}, "changes": {false, true, true}, "errors": {false, false, true},
	} {
		w := Webhook{URL: "http://x", On: on}
		if got := [3]bool{w.ShouldSend(none), w.ShouldSend(changed), w.ShouldSend(failed)}; got != want {
			t.Errorf("%s: got %v want %v", on, got, want)
		}
	}
	if (Webhook{On: "always"}).ShouldSend(changed) {
		t.Error("sent without URL")
	}
}

func TestValidate(t *testing.T) {
	if err := (Webhook{Format: "json", On: "changes"}).Validate(); err != nil {
		t.Error(err)
	}
	for _, w := range []Webhook{
		{Format: "xml", On: "changes"}, {Format: "json", On: "never"},
		{Format: "json", On: "always", URL: "hooks.example/s3cret"},
		{Format: "json", On: "always", URL: "ftp://h/s3cret"},
	} {
		if err := w.Validate(); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%+v: %v", w, err)
		}
	}
}
