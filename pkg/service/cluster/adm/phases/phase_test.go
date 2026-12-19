package phases

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/KubeOperator/kobe/api"
)

type fakeKobe struct {
	result     *api.Result
	watchText  string
	vars       map[string]string
	lastPlay   string
	lastTag    string
}

func (f *fakeKobe) RunPlaybook(name, tag string) (string, error) {
	f.lastPlay = name
	f.lastTag = tag
	return "task-123", nil
}

func (f *fakeKobe) Watch(writer io.Writer, taskId string) error {
	if f.watchText != "" && writer != nil {
		_, _ = io.WriteString(writer, f.watchText)
	}
	return nil
}

func (f *fakeKobe) GetResult(taskId string) (*api.Result, error) {
	return f.result, nil
}

func (f *fakeKobe) SetVar(key string, value string) {
	if f.vars == nil {
		f.vars = map[string]string{}
	}
	f.vars[key] = value
}

func TestRunPlaybookAndGetResult_FailedEmptyContentMustReturnError(t *testing.T) {
	fk := &fakeKobe{
		result: &api.Result{
			Finished: true,
			Success:  false,
			Content:  "",
		},
	}
	err := RunPlaybookAndGetResult(fk, "92-upgrade-cluster.yml", "", nil)
	if err == nil {
		t.Fatalf("expected error when Finished=true and Success=false with empty content, got nil")
	}
	if !strings.Contains(err.Error(), "empty output") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestRunPlaybookAndGetResult_FailedWithHostInfo(t *testing.T) {
	fk := &fakeKobe{
		result: &api.Result{
			Finished: true,
			Success:  false,
			Content:  `{"plays":[{"name":"p1","tasks":[{"name":"t1","hosts":{"m1":{"failed":true,"msg":"boom"}}}]}]}`,
		},
	}
	err := RunPlaybookAndGetResult(fk, "92-upgrade-cluster.yml", "", nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected error containing 'boom', got %v", err)
	}
}

func TestRunPlaybookAndGetResult_SuccessWaitsForWatch(t *testing.T) {
	var buf bytes.Buffer
	fk := &fakeKobe{
		watchText: "ansible output line\n",
		result: &api.Result{
			Finished: true,
			Success:  true,
			Content:  `{"plays":[]}`,
		},
	}
	if err := RunPlaybookAndGetResult(fk, "94-backup-cluster.yml", "snapshot", &buf); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if fk.lastTag != "snapshot" {
		t.Fatalf("expected tag 'snapshot', got %q", fk.lastTag)
	}
	if buf.String() != "ansible output line\n" {
		t.Fatalf("expected watch output to be flushed before return, got %q", buf.String())
	}
}
