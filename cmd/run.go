package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/onurbalmeida/k8s-cleanup/internal/engine"
	"github.com/onurbalmeida/k8s-cleanup/internal/helpers"
	"github.com/onurbalmeida/k8s-cleanup/internal/notify"
	"github.com/onurbalmeida/k8s-cleanup/internal/report"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	exitOK      = 0
	exitChanges = 2
	exitErrors  = 3
)

type cleanupRecord struct {
	Resource    string        `json:"resource"`
	Namespace   string        `json:"namespace"`
	Name        string        `json:"name"`
	State       string        `json:"state"`
	Age         time.Duration `json:"age"`
	Deleted     bool          `json:"deleted"`
	DryRun      bool          `json:"dryRun"`
	AlreadyGone bool          `json:"alreadyGone,omitempty"`
	Error       string        `json:"error,omitempty"`
	Timestamp   time.Time     `json:"ts"`
}

type runOptions struct {
	engine               engine.Config
	dryRun               bool
	concurrency          int
	maxDeletions         int
	output               string
	auditFile            string
	exitNonZeroOnChanges bool
	webhook              notify.Webhook
}

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Scan and delete old Pods and Jobs",
	Long:  "Scans namespaces and deletes Pods/Jobs that match filters and exceed the given age threshold. Defaults to dry-run for safety.",
	RunE: func(cmd *cobra.Command, args []string) error {
		opts, err := loadOptions()
		if err != nil {
			return err
		}
		cfg, err := clientConfig()
		if err != nil {
			return err
		}
		cs, err := kubernetes.NewForConfig(cfg)
		if err != nil {
			return err
		}
		code, err := runCleanup(cmd.Context(), cs, opts, os.Stdout)
		setExitCode(code)
		return err
	},
}

// runCleanup executes one scan-and-delete pass and returns the exit code.
func runCleanup(ctx context.Context, cs kubernetes.Interface, opts runOptions, stdout io.Writer) (int, error) {
	sum := report.New(opts.dryRun)
	err := cleanup(ctx, cs, opts, stdout, sum)
	if err != nil {
		sum.Error = err.Error()
	}

	log.Info().Bool("dryRun", sum.DryRun).
		Int("candidates", sum.Candidates).Int("deleted", sum.Deleted).
		Int("alreadyGone", sum.AlreadyGone).Int("errors", sum.Errors).
		Int("skipped", sum.Skipped).Interface("groups", sum.Groups).
		Msg("summary")

	if opts.webhook.ShouldSend(sum) {
		// Still notify when the run was interrupted; Send has its own timeout.
		if werr := opts.webhook.Send(context.WithoutCancel(ctx), Version, sum); werr != nil {
			log.Warn().Err(werr).Msg("webhook notification failed")
		}
	}

	switch {
	case sum.Failed():
		return exitErrors, err
	case opts.exitNonZeroOnChanges && sum.Changed():
		return exitChanges, nil
	default:
		return exitOK, nil
	}
}

func cleanup(ctx context.Context, cs kubernetes.Interface, opts runOptions, stdout io.Writer, sum *report.Summary) error {
	eng := engine.New(cs, opts.engine)
	cands, err := eng.FindCandidates(ctx)
	if err != nil {
		return err
	}
	for _, c := range cands {
		sum.Update(c.Kind, c.State, func(n *report.Counts) { n.Candidates++ })
	}
	if opts.maxDeletions > 0 && len(cands) > opts.maxDeletions {
		over := cands[opts.maxDeletions:]
		cands = cands[:opts.maxDeletions]
		for _, c := range over {
			sum.Update(c.Kind, c.State, func(n *report.Counts) { n.Skipped++ })
		}
		log.Warn().Int("limit", opts.maxDeletions).Int("skipped", len(over)).Msg("max deletions reached, keeping the newest candidates")
	}

	writer, closer, err := prepareAudit(opts.auditFile)
	if err != nil {
		return err
	}
	if closer != nil {
		defer closer()
	}

	workCh := make(chan engine.Candidate)
	resCh := make(chan cleanupRecord)
	var wg sync.WaitGroup
	for i := 0; i < max(opts.concurrency, 1); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range workCh {
				resCh <- process(ctx, eng, c, opts.dryRun)
			}
		}()
	}

	var leftover []engine.Candidate // written before resCh closes, read after
	go func() {
		for i, c := range cands {
			if ctx.Err() != nil {
				leftover = cands[i:]
				break
			}
			workCh <- c
		}
		close(workCh)
		wg.Wait()
		close(resCh)
	}()

	results := []cleanupRecord{}
	for r := range resCh {
		results = append(results, r)
		record(sum, r)
		if writer != nil {
			enc, _ := json.Marshal(r)
			_, _ = writer.Write(append(enc, '\n'))
		}
	}
	for _, c := range leftover {
		sum.Update(c.Kind, c.State, func(n *report.Counts) { n.Skipped++ })
	}
	if writer != nil {
		if err := writer.Flush(); err != nil {
			return fmt.Errorf("write audit file: %w", err)
		}
	}

	if opts.output == "json" {
		data, _ := json.MarshalIndent(results, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(data))
	}
	if len(leftover) > 0 {
		return fmt.Errorf("interrupted with %d candidates left: %w", len(leftover), ctx.Err())
	}
	return nil
}

func process(ctx context.Context, eng *engine.Engine, c engine.Candidate, dryRun bool) cleanupRecord {
	rec := cleanupRecord{
		Resource:  c.Kind,
		Namespace: c.Namespace,
		Name:      c.Name,
		State:     c.State,
		Age:       c.Age,
		DryRun:    dryRun,
		Timestamp: time.Now(),
	}
	if dryRun {
		return rec
	}
	switch err := eng.Delete(ctx, c); {
	case err == nil:
		rec.Deleted = true
	case errors.Is(err, engine.ErrAlreadyGone):
		rec.AlreadyGone = true
	default:
		rec.Error = err.Error()
	}
	return rec
}

func record(sum *report.Summary, r cleanupRecord) {
	ev, msg := log.Info(), "deleted"
	count := func(*report.Counts) {}
	switch {
	case r.Error != "":
		ev, msg = log.Error().Str("error", r.Error), "delete failed"
		count = func(n *report.Counts) { n.Errors++ }
	case r.DryRun:
		msg = "would delete"
	case r.AlreadyGone:
		msg = "already gone"
		count = func(n *report.Counts) { n.AlreadyGone++ }
	default:
		count = func(n *report.Counts) { n.Deleted++ }
	}
	sum.Update(r.Resource, r.State, count)
	ev.Str("kind", r.Resource).Str("ns", r.Namespace).Str("name", r.Name).Str("state", r.State).Dur("age", r.Age).Msg(msg)
}

func loadOptions() (runOptions, error) {
	var opts runOptions
	olderThan, err := helpers.ParseDuration(viper.GetString("olderThan"))
	if err != nil {
		return opts, fmt.Errorf("--older-than: %w", err)
	}
	perState := map[string]*time.Duration{}
	for key, flag := range map[string]string{
		"completedOlderThan": "completed-older-than",
		"failedOlderThan":    "failed-older-than",
		"evictedOlderThan":   "evicted-older-than",
	} {
		v := viper.GetString(key)
		if v == "" {
			continue
		}
		d, err := helpers.ParseDuration(v)
		if err != nil {
			return opts, fmt.Errorf("--%s: %w", flag, err)
		}
		perState[key] = &d
	}

	kinds := viper.GetStringSlice("kinds")
	if err := helpers.ValidateKinds(kinds); err != nil {
		return opts, fmt.Errorf("--kind: %w", err)
	}

	namespaces := []string{"default"}
	if ns := viper.GetString("namespace"); ns != "" {
		namespaces = []string{ns}
	}
	pk, pv := helpers.ParseKV(viper.GetString("protectLabel"))

	opts = runOptions{
		engine: engine.Config{
			OlderThan:          olderThan,
			CompletedOlderThan: perState["completedOlderThan"],
			FailedOlderThan:    perState["failedOlderThan"],
			EvictedOlderThan:   perState["evictedOlderThan"],
			Kinds:              kinds,
			AllNamespaces:      viper.GetBool("allNamespaces"),
			Namespaces:         namespaces,
			ExcludeNamespaces:  viper.GetStringSlice("excludeNamespaces"),
			LabelSelector:      viper.GetString("labelSelector"),
			FieldSelector:      viper.GetString("fieldSelector"),
			IncludeCompleted:   viper.GetBool("completed"),
			IncludeFailed:      viper.GetBool("failed"),
			IncludeEvicted:     viper.GetBool("evicted"),
			ProtectKey:         pk,
			ProtectVal:         pv,
		},
		dryRun:               viper.GetBool("dryRun"),
		concurrency:          viper.GetInt("concurrency"),
		maxDeletions:         viper.GetInt("maxDeletions"),
		output:               strings.ToLower(viper.GetString("output")),
		auditFile:            viper.GetString("auditFile"),
		exitNonZeroOnChanges: viper.GetBool("exitNonZeroOnChanges"),
		webhook: notify.Webhook{
			URL:    strings.TrimSpace(viper.GetString("webhookUrl")),
			Format: strings.ToLower(viper.GetString("webhookFormat")),
			On:     strings.ToLower(viper.GetString("webhookOn")),
		},
	}
	if opts.output != "text" && opts.output != "json" {
		return opts, fmt.Errorf("--output: unsupported format %q (supported: text, json)", opts.output)
	}
	if opts.maxDeletions < 0 {
		return opts, errors.New("--max-deletions must not be negative")
	}
	return opts, opts.webhook.Validate()
}

func clientConfig() (*rest.Config, error) {
	loading := clientcmd.NewDefaultClientConfigLoadingRules()
	overrides := &clientcmd.ConfigOverrides{}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, overrides).ClientConfig()
}

func prepareAudit(path string) (*bufio.Writer, func(), error) {
	if path == "" {
		return nil, nil, nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	w := bufio.NewWriter(f)
	closeFn := func() {
		_ = w.Flush()
		_ = f.Close()
	}
	return w, closeFn, nil
}

func init() {
	f := runCmd.Flags()
	f.Bool("dry-run", true, "Simulate without deleting")
	f.String("older-than", "24h", "Age threshold (e.g., 30m, 24h, 7d, 2w)")
	f.String("completed-older-than", "", "Age threshold for Completed/Succeeded (default: --older-than)")
	f.String("failed-older-than", "", "Age threshold for Failed (default: --older-than)")
	f.String("evicted-older-than", "", "Age threshold for Evicted (default: --older-than)")
	f.StringSlice("kind", []string{"pod", "job"}, "Resource kinds: pod,job")
	f.String("namespace", "default", "Target namespace")
	f.Bool("all-namespaces", false, "Process all namespaces")
	f.StringSlice("exclude-ns", []string{"kube-system", "kube-public"}, "Namespaces to exclude")
	f.String("label-selector", "", "Label selector")
	f.String("field-selector", "", "Field selector")
	f.Bool("completed", true, "Include Completed/Succeeded")
	f.Bool("failed", true, "Include Failed")
	f.Bool("evicted", true, "Include Evicted (pods)")
	f.String("protect", "keep=true", "Protect resources with this label (key[=value])")
	f.Int("concurrency", 10, "Concurrent deletions")
	f.Int("max-deletions", 0, "Delete at most N resources per run, oldest first (0 = no limit)")
	f.String("output", "text", "Output format: text|json")
	f.String("audit-file", "", "Write NDJSON audit events to file")
	f.Bool("exit-nonzero-on-changes", false, "Exit with code 2 if resources were deleted, or would be in dry-run")
	f.String("webhook-url", "", "POST the run summary to this URL (prefer the K8S_CLEANUP_WEBHOOK_URL variable)")
	f.String("webhook-format", "json", "Webhook payload: json|slack")
	f.String("webhook-on", "changes", "When to notify: always|changes|errors (changes includes errors)")

	for key, flag := range map[string]string{
		"dryRun":               "dry-run",
		"olderThan":            "older-than",
		"completedOlderThan":   "completed-older-than",
		"failedOlderThan":      "failed-older-than",
		"evictedOlderThan":     "evicted-older-than",
		"kinds":                "kind",
		"namespace":            "namespace",
		"allNamespaces":        "all-namespaces",
		"excludeNamespaces":    "exclude-ns",
		"labelSelector":        "label-selector",
		"fieldSelector":        "field-selector",
		"completed":            "completed",
		"failed":               "failed",
		"evicted":              "evicted",
		"protectLabel":         "protect",
		"concurrency":          "concurrency",
		"maxDeletions":         "max-deletions",
		"output":               "output",
		"auditFile":            "audit-file",
		"exitNonZeroOnChanges": "exit-nonzero-on-changes",
		"webhookUrl":           "webhook-url",
		"webhookFormat":        "webhook-format",
		"webhookOn":            "webhook-on",
	} {
		_ = viper.BindPFlag(key, f.Lookup(flag))
	}
	_ = viper.BindEnv("webhookUrl", "K8S_CLEANUP_WEBHOOK_URL")

	rootCmd.AddCommand(runCmd)
}
