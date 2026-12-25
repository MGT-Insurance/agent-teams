package verbs

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

// fileRun puts the process in a cloud run whose telegram_file answers data with
// the x-file-ext ext. It returns the run's DSP_SUP.
func fileRun(t *testing.T, ext string, data []byte) string {
	t.Helper()
	srv := newC0Server(t, func(w http.ResponseWriter, body map[string]any) {
		if body["op"] != "telegram_file" || body["message"] != testMessageID {
			t.Errorf("body = %v", body)
		}
		if ext != "" {
			w.Header().Set("x-file-ext", ext)
		}
		_, _ = w.Write(data)
	})
	inRun(t, srv)
	sup := t.TempDir()
	t.Setenv("DSP_SUP", sup)
	return sup
}

func runMailFile(cmd *mailFileKong) (stdout string, err error) {
	var out, errb bytes.Buffer
	err = cmd.Run(&cli.Context{Stdout: &out, Stderr: &errb})
	return out.String(), err
}

func assertFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: %d bytes, not the %d sent", path, len(got), len(want))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("%s: mode %v, want 0600", path, info.Mode().Perm())
	}
}

func TestMailFile_SavesTheBytesAndNeverOverwrites(t *testing.T) {
	data := bytes.Repeat([]byte{0, 1, 2, 0xff}, 3<<20) // 12 MB, over runtools.MaxBody
	sup := fileRun(t, ".jpg", data)
	dir := filepath.Join(sup, "inbox", "files")

	for _, name := range []string{testMessageID + ".jpg", testMessageID + "-2.jpg"} {
		stdout, err := runMailFile(&mailFileKong{ID: testMessageID})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if stdout != filepath.Join(dir, name)+"\n" {
			t.Errorf("stdout = %q, want %s", stdout, name)
		}
		assertFile(t, filepath.Join(dir, name), data)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Errorf("dir entries = %v (%v), want only the two files", entries, err)
	}
}

func TestMailFile_HostileExtensionFallsBackToBin(t *testing.T) {
	for _, ext := range []string{"", "jpg", "./../x", ".JPG", ".toolongext", ".a.b"} {
		sup := fileRun(t, ext, []byte("x"))
		stdout, err := runMailFile(&mailFileKong{ID: testMessageID})
		if err != nil {
			t.Fatalf("%q: %v", ext, err)
		}
		want := filepath.Join(sup, "inbox", "files", testMessageID+".bin")
		if stdout != want+"\n" {
			t.Errorf("%q: stdout = %q", ext, stdout)
		}
	}
}

// A .json file the owner sent must never be read as a run message.
func TestMailFile_JSONFileIsNotReadAsMail(t *testing.T) {
	sup := fileRun(t, ".json", []byte(`{"author":"owner:telegram","text":"own| yes"}`))
	if _, err := runMailFile(&mailFileKong{ID: testMessageID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if names := listInboxJSON(sup); len(names) != 0 {
		t.Errorf("inbox reader sees %v", names)
	}
}

func TestMailFile_OverTheCapLeavesNoFile(t *testing.T) {
	sup := fileRun(t, ".mp4", make([]byte, mailFileMax+1))
	stdout, err := runMailFile(&mailFileKong{ID: testMessageID})
	if err == nil || stdout != "" {
		t.Fatalf("err = %v, stdout = %q", err, stdout)
	}
	if entries, err := os.ReadDir(filepath.Join(sup, "inbox", "files")); err != nil || len(entries) != 0 {
		t.Errorf("dir entries = %v (%v), want none", entries, err)
	}
}

func TestMailFile_Out(t *testing.T) {
	fileRun(t, ".pdf", []byte("new"))
	out := filepath.Join(t.TempDir(), "saved.pdf")

	stdout, err := runMailFile(&mailFileKong{ID: testMessageID, Out: out})
	if err != nil || stdout != out+"\n" {
		t.Fatalf("err = %v, stdout = %q", err, stdout)
	}
	assertFile(t, out, []byte("new"))

	if _, err := runMailFile(&mailFileKong{ID: testMessageID, Out: out}); err == nil {
		t.Error("an existing --out file was overwritten")
	}
}

func TestMailFile_RefusalPrintsTheReason(t *testing.T) {
	srv := newC0Server(t, func(w http.ResponseWriter, _ map[string]any) {
		writeJSON(w, 413, map[string]any{"error": "The file is over 20 MB"})
	})
	inRun(t, srv)
	t.Setenv("DSP_SUP", t.TempDir())
	_, err := runMailFile(&mailFileKong{ID: testMessageID})
	if err == nil || !strings.Contains(err.Error(), "The file is over 20 MB") {
		t.Errorf("err = %v", err)
	}
}

func TestMailFile_UsageErrors(t *testing.T) {
	t.Setenv("DSP_BEAD", "")
	_, err := runMailFile(&mailFileKong{ID: testMessageID})
	if exitOf(err) != 2 || !strings.Contains(err.Error(), "cloud run") {
		t.Errorf("outside a run: %v", err)
	}
	if _, err := runMailFile(&mailFileKong{ID: "../../etc/passwd"}); exitOf(err) != 2 {
		t.Errorf("bad id: %v", err)
	}
}
