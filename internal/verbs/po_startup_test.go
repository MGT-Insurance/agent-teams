package verbs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// poStartupEnv is the environment a real PO session has: role po and a valid
// Claude session id (startup refuses without them).
func poStartupEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ATEAM_ROLE", "po")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-1")
}

func poCharterFile(t *testing.T, body string) string {
	t.Helper()
	poStartupEnv(t)
	p := filepath.Join(t.TempDir(), "c.md")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func poSampleCharter(t *testing.T, area string) string {
	t.Helper()
	data, err := os.ReadFile("../po/testdata/sample-charter.md")
	if err != nil {
		t.Fatal(err)
	}
	return poCharterFile(t, strings.Replace(string(data), "area: quoting", "area: "+area, 1))
}

func poStartupFixture(t *testing.T) (*memBD, string) {
	t.Helper()
	m := newMemBD()
	m.mem["po:quoting:view"] = "revised: 2026-11-20T00:00:00Z\nQuoting is healthy."
	m.mem["po:quoting:persona"] = "Calm, numbers-first quoting owner."
	m.mem["po:quoting:commitments"] = "- ship rate-cache by Friday"
	m.mem["po:quoting:claim:at-1"] = `{"fit":"clear","reason":"rating","at":"2026-11-24T00:00:00Z","lead":true}`
	m.mem["po:pricing:claim:at-9"] = `{"fit":"clear"}`
	m.mem["po:fresh:shared-rule"] = "RULE: shared po lesson."
	m.mem["po-quoting:fresh:area-rule"] = "RULE: quoting lesson."
	return m, poSampleCharter(t, "quoting")
}

func TestPoStartup_Golden(t *testing.T) {
	old := poStartupNow
	poStartupNow = func() time.Time { return time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC) }
	defer func() { poStartupNow = old }()
	m, charter := poStartupFixture(t)
	ctx, out, _ := hostedLedgerCtx(t, m)
	recordCtx, _, _ := hostedLedgerCtx(t, m)
	cmd := &stewardLedgerRecordKong{Category: "claim", Persona: "po-quoting", Initiative: "at-1", Recommendation: "r", Verdict: "accepted"}
	if err := cmd.Run(recordCtx); err != nil {
		t.Fatal(err)
	}
	if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"## Charter\nCharter " + charter + " (valid): area=quoting",
		"- rating (Rating engine) words=[rating, rate, premium]",
		"- g-latency: Quotes return quickly; done when: p95 quote latency under 5s for a week; signals: quote-p95",
		"## View\nview last revised 3 days ago\n",
		"Quoting is healthy.",
		"## Persona\nCalm, numbers-first quoting owner.",
		"## Open commitments\n- ship rate-cache by Friday",
		"## Claims\n- at-1: {\"fit\":\"clear\",\"reason\":\"rating\",\"at\":\"2026-11-24T00:00:00Z\",\"lead\":true}\n",
		"## Ledger stats (po-quoting)\n",
		"claim",
		"RULE: shared po lesson.",
		"RULE: quoting lesson.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "at-9") || strings.Contains(got, "DRAFTING") {
		t.Errorf("leaked other area's claim or banner:\n%s", got)
	}
	order := []string{"## Charter", "## View", "## Persona", "## Open commitments", "## Claims", "## Ledger rules", "## Ledger stats", "## PO learnings (shared", "## PO learnings (po-quoting"}
	last := -1
	for _, h := range order {
		i := strings.Index(got, h)
		if i <= last {
			t.Errorf("section %q out of order (%d <= %d)", h, i, last)
		}
		last = i
	}
	if len(got) > poStartupLimit {
		t.Errorf("over cap: %d", len(got))
	}
}

func TestPoStartup_DraftingBanner(t *testing.T) {
	m, _ := poStartupFixture(t)
	bad := poCharterFile(t, "---\narea: quoting\nmission: x\n---\n")
	for name, path := range map[string]string{
		"invalid":  bad,
		"missing":  filepath.Join(t.TempDir(), "nope.md"),
		"mismatch": poSampleCharter(t, "other"),
	} {
		ctx, out, _ := hostedLedgerCtx(t, m)
		if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: path}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(out.String(), "## Charter\nDRAFTING MODE:") || !strings.Contains(out.String(), "## Claims\n- at-1") {
			t.Errorf("%s: no banner or rest not loaded:\n%s", name, out.String())
		}
	}
}

func TestPoStartup_UnreachablePrintsNothing(t *testing.T) {
	m, charter := poStartupFixture(t)
	ctx, out, _ := hostedLedgerCtx(t, m)
	m.err = errors.New("Dolt server unreachable")
	if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err == nil || out.Len() != 0 {
		t.Fatalf("err %v, out %q", err, out.String())
	}
}

func TestPoStartup_OverLimitPrintsNothing(t *testing.T) {
	m, charter := poStartupFixture(t)
	m.mem["po-quoting:fresh:big"] = strings.Repeat("x", poStartupLimit)
	ctx, out, _ := hostedLedgerCtx(t, m)
	err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter})
	if err == nil || !strings.Contains(err.Error(), "over the") || out.Len() != 0 {
		t.Fatalf("err %v, out len %d", err, out.Len())
	}
}

func TestPoStartup_BadArea(t *testing.T) {
	ctx, _, _ := hostedLedgerCtx(t, newMemBD())
	if err := poStartupRun(ctx, &poStartupKong{Area: "Bad Area"}); err == nil {
		t.Fatal("want error")
	}
}

// PO state keys must never read as role learnings.
func TestPoStateKeysAreNotLearnings(t *testing.T) {
	m := newMemBD()
	m.mem["po:quoting:view"] = "STATE-VIEW"
	m.mem["po:hot:view"] = "LEARNING-HOT-VIEW" // tier word, not an area: a real learning
	m.mem["po:quoting:claim:at-1"] = "STATE-CLAIM"
	for _, withLearning := range []bool{false, true} {
		if withLearning {
			m.mem["po:fresh:real"] = "RULE: real"
		}
		ctx, out, _ := hostedLedgerCtx(t, m)
		if err := runLearnings(ctx, "po"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "LEARNING-HOT-VIEW") {
			t.Errorf("learning po:hot:view hidden by the guard: %s", out.String())
		}
		if strings.Contains(out.String(), "STATE-") {
			t.Errorf("learnings served state (learning=%v): %s", withLearning, out.String())
		}
		ctx, out, _ = hostedLedgerCtx(t, m)
		if err := runRecall(ctx, "po", "VIEW STATE claim"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "STATE-") || strings.Contains(out.String(), "po:quoting") || !strings.Contains(out.String(), "LEARNING-HOT-VIEW") {
			t.Errorf("recall matched state: %s", out.String())
		}
	}
	if !isPOStateKey("po:quoting:reading:f:s:2026-01-01T00:00:00Z") || isPOStateKey("po:fresh:x") || isPOStateKey("steward:hot:view") {
		t.Error("isPOStateKey misclassifies")
	}
}

func TestPoStateOnlyRoleNotListed(t *testing.T) {
	m := newMemBD()
	m.mem["po:quoting:view"] = "v"
	m.mem["dri:fresh:x"] = "y"
	ctx, out, _ := hostedLedgerCtx(t, m)
	if err := runRoles(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "po") {
		t.Errorf("roles lists po from state keys only: %q", out.String())
	}
}

func TestPoStartup_EmptyPersonaCommitments(t *testing.T) {
	m, charter := poStartupFixture(t)
	delete(m.mem, "po:quoting:persona")
	delete(m.mem, "po:quoting:commitments")
	ctx, out, _ := hostedLedgerCtx(t, m)
	if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Persona\n(none yet)\n", "## Open commitments\n(none yet)\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestPoStartup_CharterRequired(t *testing.T) {
	ctx, out, _ := hostedLedgerCtx(t, newMemBD())
	err := poStartupRun(ctx, &poStartupKong{Area: "quoting"})
	if err == nil || !strings.Contains(err.Error(), "--charter") || out.Len() != 0 {
		t.Fatalf("err %v, out %q", err, out.String())
	}
}

func TestPoStartup_WritesSessionMarker(t *testing.T) {
	m, charter := poStartupFixture(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-abc_123")
	ctx, _, _ := hostedLedgerCtx(t, m)
	if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(ctx.Home, "po-sessions", "sess-abc_123"))
	if err != nil {
		t.Fatalf("marker not written: %v", err)
	}
	if want := "charter: " + charter + "\narea: quoting\n"; string(data) != want {
		t.Fatalf("marker = %q, want %q", data, want)
	}
}

func TestPoStartup_InvalidSessionEnvFailsAndWritesNoMarker(t *testing.T) {
	for _, sid := range []string{"", "../escape", "has space"} {
		m, charter := poStartupFixture(t)
		t.Setenv("CLAUDE_CODE_SESSION_ID", sid)
		ctx, _, _ := hostedLedgerCtx(t, m)
		if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err == nil {
			t.Fatalf("sid %q: want error", sid)
		}
		if _, err := os.Stat(filepath.Join(ctx.Home, "po-sessions")); !os.IsNotExist(err) {
			t.Fatalf("sid %q: po-sessions exists (err=%v)", sid, err)
		}
	}
}

func TestPoStartup_RefusesWithoutRolePo(t *testing.T) {
	m, charter := poStartupFixture(t)
	t.Setenv("ATEAM_ROLE", "dri")
	ctx, out, _ := hostedLedgerCtx(t, m)
	err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter})
	if err == nil || !strings.Contains(err.Error(), "ATEAM_ROLE") || out.Len() != 0 {
		t.Fatalf("err=%v out=%d, want ATEAM_ROLE refusal with no stdout", err, out.Len())
	}
	if _, serr := os.Stat(filepath.Join(ctx.Home, "po-sessions")); serr == nil {
		t.Fatal("marker dir written despite refusal")
	}
}

func TestPoStartup_FailsLoudWhenFenceNotArmed(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, home string){
		"empty session id": func(t *testing.T, _ string) { t.Setenv("CLAUDE_CODE_SESSION_ID", "") },
		"marker dir blocked": func(t *testing.T, home string) {
			if err := os.WriteFile(filepath.Join(home, "po-sessions"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, charter := poStartupFixture(t)
			ctx, out, _ := hostedLedgerCtx(t, m)
			setup(t, ctx.Home)
			err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter})
			if err == nil || !strings.Contains(err.Error(), "po fence NOT active") || out.Len() != 0 {
				t.Fatalf("err=%v out=%d, want 'po fence NOT active' and no stdout", err, out.Len())
			}
		})
	}
}

// A cloud PO (Dispatcher cli_run) has neither ATEAM_ROLE nor a Claude session
// id: startup prints the full text, exits 0, and arms no fence marker.
func TestPoStartup_UnsetRolePrintsTextWithoutMarker(t *testing.T) {
	m, charter := poStartupFixture(t)
	t.Setenv("ATEAM_ROLE", "")
	os.Unsetenv("ATEAM_ROLE")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	os.Unsetenv("CLAUDE_CODE_SESSION_ID")
	ctx, out, _ := hostedLedgerCtx(t, m)
	if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err != nil {
		t.Fatalf("unset role: %v", err)
	}
	for _, want := range []string{"## Charter\nCharter " + charter + " (valid)", "## View", "Quoting is healthy.", "RULE: quoting lesson."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(ctx.Home, "po-sessions")); !os.IsNotExist(err) {
		t.Fatalf("po-sessions written with role unset (err=%v)", err)
	}
}

// With a session id present but the role unset (a stray DRI), still no marker.
func TestPoStartup_UnsetRoleWithSessionIDWritesNoMarker(t *testing.T) {
	m, charter := poStartupFixture(t)
	t.Setenv("ATEAM_ROLE", "")
	os.Unsetenv("ATEAM_ROLE")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-stray")
	ctx, _, _ := hostedLedgerCtx(t, m)
	if err := poStartupRun(ctx, &poStartupKong{Area: "quoting", Charter: charter}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ctx.Home, "po-sessions")); !os.IsNotExist(err) {
		t.Fatalf("po-sessions written with role unset (err=%v)", err)
	}
}
