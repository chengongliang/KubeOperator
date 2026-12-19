package kobe

import "testing"

func TestGatherFailedInfo(t *testing.T) {
	r := Result{
		Plays: []Play{
			{
				Name: "upgrade",
				Tasks: []Task{
					{
						Name: "task-1-fail-on-hostA",
						Hosts: map[string]map[string]interface{}{
							"hostA": {"failed": true, "msg": "disk full"},
							"hostB": {"failed": false, "msg": "ok"},
						},
					},
					{
						Name: "task-2-succeed-on-hostB",
						Hosts: map[string]map[string]interface{}{
							"hostA": {"failed": "not-a-bool"},
							"hostB": {"changed": true},
							"hostC": {"unreachable": true, "msg": "ssh timeout"},
						},
					},
				},
			},
		},
	}

	r.GatherFailedInfo()

	if len(r.HostFailedInfo) != 2 {
		t.Fatalf("expected 2 failed hosts, got %d: %+v", len(r.HostFailedInfo), r.HostFailedInfo)
	}
	if r.HostFailedInfo["hostA"] == "" {
		t.Fatalf("expected hostA failure to be preserved")
	}
	if r.HostFailedInfo["hostC"] == "" {
		t.Fatalf("expected hostC unreachable failure to be recorded")
	}
	if _, exists := r.HostFailedInfo["hostB"]; exists {
		t.Fatalf("expected healthy hostB not to appear in HostFailedInfo")
	}
}

func TestGatherFailedInfoAllSuccess(t *testing.T) {
	r := Result{
		Plays: []Play{
			{
				Name: "ok-play",
				Tasks: []Task{
					{
						Name: "task-ok",
						Hosts: map[string]map[string]interface{}{
							"node-1": {"ok": true, "failed": false},
						},
					},
				},
			},
		},
	}
	r.GatherFailedInfo()
	if len(r.HostFailedInfo) != 0 {
		t.Fatalf("expected empty HostFailedInfo, got %+v", r.HostFailedInfo)
	}
}
