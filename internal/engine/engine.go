package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/onurbalmeida/k8s-cleanup/internal/helpers"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/pager"
)

// ErrAlreadyGone reports that a candidate disappeared between scan and delete,
// e.g. a Pod removed together with its Job.
var ErrAlreadyGone = errors.New("resource already gone")

type Config struct {
	OlderThan time.Duration
	// Per-state overrides of OlderThan; nil means "use OlderThan".
	CompletedOlderThan *time.Duration
	FailedOlderThan    *time.Duration
	EvictedOlderThan   *time.Duration

	Kinds             []string
	AllNamespaces     bool
	Namespaces        []string
	ExcludeNamespaces []string
	LabelSelector     string
	FieldSelector     string
	IncludeCompleted  bool
	IncludeFailed     bool
	IncludeEvicted    bool
	ProtectKey        string
	ProtectVal        string
}

type Candidate struct {
	Kind      string
	Namespace string
	Name      string
	UID       types.UID
	State     string
	Age       time.Duration
}

type Engine struct {
	kube kubernetes.Interface
	cfg  Config
}

func New(kube kubernetes.Interface, cfg Config) *Engine {
	return &Engine{kube: kube, cfg: cfg}
}

// FindCandidates returns every resource that matches the filters, oldest first.
func (e *Engine) FindCandidates(ctx context.Context) ([]Candidate, error) {
	namespaces, err := e.resolveNamespaces(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	opts := metav1.ListOptions{
		LabelSelector: e.cfg.LabelSelector,
		FieldSelector: e.cfg.FieldSelector,
	}
	var out []Candidate
	consider := func(kind string, meta metav1.ObjectMeta, state string, ref time.Time) {
		age := now.Sub(ref)
		if e.protected(meta.Labels) || !e.stateIncluded(state) || age < e.threshold(state) {
			return
		}
		out = append(out, Candidate{
			Kind:      kind,
			Namespace: meta.Namespace,
			Name:      meta.Name,
			UID:       meta.UID,
			State:     state,
			Age:       age,
		})
	}

	if helpers.HasKind(e.cfg.Kinds, "pod") {
		for _, ns := range namespaces {
			err := pager.New(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
				return e.kube.CoreV1().Pods(ns).List(ctx, o)
			}).EachListItem(ctx, opts, func(obj runtime.Object) error {
				p, ok := obj.(*corev1.Pod)
				if !ok {
					return fmt.Errorf("unexpected object %T in pod list", obj)
				}
				ref := p.CreationTimestamp.Time
				if p.Status.StartTime != nil {
					ref = p.Status.StartTime.Time
				}
				consider("pod", p.ObjectMeta, helpers.PodState(p), ref)
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("list pods in namespace %q: %w", ns, err)
			}
		}
	}

	if helpers.HasKind(e.cfg.Kinds, "job") {
		for _, ns := range namespaces {
			err := pager.New(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
				return e.kube.BatchV1().Jobs(ns).List(ctx, o)
			}).EachListItem(ctx, opts, func(obj runtime.Object) error {
				j, ok := obj.(*batchv1.Job)
				if !ok {
					return fmt.Errorf("unexpected object %T in job list", obj)
				}
				consider("job", j.ObjectMeta, helpers.JobState(j), helpers.JobRefTime(j))
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("list jobs in namespace %q: %w", ns, err)
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Age > out[j].Age })
	return out, nil
}

// Delete removes the candidate. It returns ErrAlreadyGone when the scanned
// object no longer exists, including when a new object now uses its name.
func (e *Engine) Delete(ctx context.Context, c Candidate) error {
	pp := metav1.DeletePropagationForeground
	opts := metav1.DeleteOptions{PropagationPolicy: &pp}
	if c.UID != "" {
		opts.Preconditions = &metav1.Preconditions{UID: &c.UID}
	}
	var err error
	switch c.Kind {
	case "pod":
		err = e.kube.CoreV1().Pods(c.Namespace).Delete(ctx, c.Name, opts)
	case "job":
		err = e.kube.BatchV1().Jobs(c.Namespace).Delete(ctx, c.Name, opts)
	default:
		return fmt.Errorf("unsupported kind %q", c.Kind)
	}
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return ErrAlreadyGone
	}
	return err
}

// threshold returns the minimum age for a state, falling back to OlderThan.
func (e *Engine) threshold(state string) time.Duration {
	var d *time.Duration
	switch lower(state) {
	case "succeeded":
		d = e.cfg.CompletedOlderThan
	case "failed":
		d = e.cfg.FailedOlderThan
	case "evicted":
		d = e.cfg.EvictedOlderThan
	}
	if d == nil {
		return e.cfg.OlderThan
	}
	return *d
}

func (e *Engine) resolveNamespaces(ctx context.Context) ([]string, error) {
	if e.cfg.AllNamespaces {
		nsList, err := e.kube.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		return helpers.FilterNamespaces(nsList, e.cfg.ExcludeNamespaces), nil
	}
	if len(e.cfg.Namespaces) == 0 {
		return []string{"default"}, nil
	}
	return e.cfg.Namespaces, nil
}

func (e *Engine) stateIncluded(state string) bool {
	s := lower(state)
	switch s {
	case "succeeded":
		return e.cfg.IncludeCompleted
	case "failed":
		return e.cfg.IncludeFailed
	case "evicted":
		return e.cfg.IncludeEvicted
	default:
		return false
	}
}

func (e *Engine) protected(labels map[string]string) bool {
	if e.cfg.ProtectKey == "" {
		return false
	}
	if e.cfg.ProtectVal == "" {
		_, ok := labels[e.cfg.ProtectKey]
		return ok
	}
	return labels[e.cfg.ProtectKey] == e.cfg.ProtectVal
}

func lower(s string) string {
	b := []byte(s)
	for i := range b {
		if 'A' <= b[i] && b[i] <= 'Z' {
			b[i] = b[i] + 32
		}
	}
	return string(b)
}
