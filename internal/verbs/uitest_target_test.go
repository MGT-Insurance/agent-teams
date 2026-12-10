package verbs

import (
	"net/http"
	"strings"
	"testing"
)

const uiTestPreview = "https://mithril-git-feat-x.mgtinsurance.app"

func (h *uiHarness) fileTarget(target string, needs ...string) error {
	cmd := &uiTestFileKong{Worktree: "/wt", Scope: "mithril-remote", ItemsFile: h.itemsFile("- check\n"), Target: target, Needs: needs, deps: h.deps}
	return cmd.Run(h.ctx)
}

func TestUITarget_RejectsBadShapesAndNeeds(t *testing.T) {
	for _, target := range []string{
		"https://a.mgtinsurance.app/path", "https://a.mgtinsurance.app:8443", "https://a.mgtinsurance.app/?q=1",
		"http://a.mgtinsurance.app", "https://a.mgtinsurance.app\nx: y", "https://u@a.mgtinsurance.app",
		"https://a.mgtinsurance.app#f", "https://a.mgtinsurance.app ", "Main", "a.mgtinsurance.app",
	} {
		h := newUIHarness(t, uiFullConfig)
		err := h.fileTarget(target)
		if exitOf(err) != 2 {
			t.Errorf("target %q: exit %d err %v, want 2", target, exitOf(err), err)
		}
		if len(h.filed) != 0 || len(h.gitCalls) != 0 {
			t.Errorf("target %q: something was touched", target)
		}
	}
	h := newUIHarness(t, uiFullConfig)
	err := h.fileTarget("main", "socotra-tenant")
	if exitOf(err) != 2 || err == nil || !strings.Contains(err.Error(), "--needs is not supported with --target: it configures a local server") {
		t.Errorf("needs+target: exit %d err %v", exitOf(err), err)
	}
}

func TestUITarget_LocalFilingWritesTargetHeaderOnlyWhenGiven(t *testing.T) {
	for _, target := range []string{"main", uiTestPreview, uiTestPreview + "/"} {
		h := newUIHarness(t, uiFullConfig)
		if err := h.fileTarget(target); err != nil {
			t.Fatalf("%q: Run: %v", target, err)
		}
		if !strings.Contains(h.filed[0].body, "\ntarget: "+target+"\n---\n") {
			t.Errorf("%q: body = %q", target, h.filed[0].body)
		}
	}
	h := newUIHarness(t, uiFullConfig)
	if err := h.fileTarget(""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.filed[0].body, "target") {
		t.Errorf("no-target body = %q", h.filed[0].body)
	}
}

func TestUITarget_RunToolsSendsTargetAndAcceptsEcho(t *testing.T) {
	srv := newC0Server(t, func(w http.ResponseWriter, _ map[string]any) {
		writeJSON(w, 200, map[string]any{"id": "dsp-t1", "url": "u", "created": true, "type": "ui-test", "target": uiTestPreview})
	})
	h := newUIHarness(t, "")
	inRun(t, srv)
	h.deps.httpDo = nil
	if err := h.fileTarget(uiTestPreview); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := srv.requests[0]["target"]; got != uiTestPreview {
		t.Errorf("target sent = %v", got)
	}
	if strings.TrimSpace(h.stdout.String()) != "dsp-t1" {
		t.Errorf("stdout = %q", h.stdout.String())
	}
}

func TestUITarget_RunToolsAbsentWhenNotGiven(t *testing.T) {
	srv := newC0Server(t, func(w http.ResponseWriter, _ map[string]any) {
		writeJSON(w, 200, map[string]any{"id": "dsp-t1", "url": "u", "created": true, "type": "ui-test"})
	})
	h := newUIHarness(t, "")
	inRun(t, srv)
	h.deps.httpDo = nil
	if err := h.fileTarget(""); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, ok := srv.requests[0]["target"]; ok {
		t.Errorf("request carries target: %v", srv.requests[0])
	}
}

func TestUITarget_RunToolsMissingOrWrongEchoExits5(t *testing.T) {
	for name, echo := range map[string]any{"omitted": nil, "wrong": "main"} {
		srv := newC0Server(t, func(w http.ResponseWriter, _ map[string]any) {
			resp := map[string]any{"id": "dsp-t1", "url": "u", "created": true, "type": "ui-test"}
			if echo != nil {
				resp["target"] = echo
			}
			writeJSON(w, 200, resp)
		})
		h := newUIHarness(t, "")
		inRun(t, srv)
		h.deps.httpDo = nil
		err := h.fileTarget(uiTestPreview)
		if exitOf(err) != uiExitIneligible {
			t.Errorf("%s: exit = %d, want %d (%v)", name, exitOf(err), uiExitIneligible, err)
		}
		if h.stdout.String() != "" || !strings.Contains(h.stderr.String(), "Dispatcher does not support --target yet; test locally") ||
			!strings.Contains(h.stderr.String(), "dsp-t1 was filed without that target") {
			t.Errorf("%s: stdout %q stderr %q", name, h.stdout.String(), h.stderr.String())
		}
	}
}
