package verbs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/runtools"
)

// mailFileMax is the most bytes `mail file` saves. It is Telegram's download
// limit for bots.
const mailFileMax = 20 << 20

const mailFileTimeout = 5 * time.Minute

// mailFileExt is the only extension taken from the server; anything else
// becomes ".bin".
var mailFileExt = regexp.MustCompile(`^\.[a-z0-9]{1,8}$`)

// mailFileKong implements `ateam mail file`.
type mailFileKong struct {
	ID  string `arg:"" name:"id" help:"Message id from the inbox text."`
	Out string `name:"out" help:"Save to this path instead; it must not exist yet."`
}

// Run downloads the file of one of the owner's messages and prints the path it
// was saved to. It never overwrites a file.
func (c *mailFileKong) Run(ctx *cli.Context) error {
	if !ownerMessageID.MatchString(c.ID) {
		return cli.Usagef("ateam mail file: the id is the message id from the inbox text (20 to 40 lowercase letters and digits), not %q", c.ID)
	}
	client, ok := runtools.FromEnv()
	if !ok {
		return cli.Usagef("ateam mail file: this only works in a Dispatcher cloud run")
	}
	dir := filepath.Dir(c.Out)
	if c.Out == "" {
		sup := os.Getenv("DSP_SUP")
		if sup == "" {
			return errors.New("ateam mail file: DSP_BEAD is set but DSP_SUP is empty")
		}
		// A subdirectory, so the inbox reader never takes a .json file as mail.
		dir = filepath.Join(sup, "inbox", "files")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("ateam mail file: %w", err)
		}
	} else if _, err := os.Lstat(c.Out); err == nil {
		return fmt.Errorf("ateam mail file: %s already exists", c.Out)
	}

	req, err := client.Request(map[string]string{"op": "telegram_file", "message": c.ID})
	if err != nil {
		return fmt.Errorf("ateam mail file: %w", err)
	}
	resp, err := (&http.Client{Timeout: mailFileTimeout}).Do(req)
	if err != nil {
		return fmt.Errorf("ateam mail file: run-tools telegram_file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return fmt.Errorf("ateam mail file: %s", mailHeaderField(runtools.Error("telegram_file", resp.StatusCode, body).Error()))
	}

	// CreateTemp makes the file with mode 0600.
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return fmt.Errorf("ateam mail file: %w", err)
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, mailFileMax+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("ateam mail file: download: %w", err)
	}
	if n > mailFileMax {
		return fmt.Errorf("ateam mail file: the file is over %d bytes; nothing was saved", mailFileMax)
	}

	ext := resp.Header.Get("x-file-ext")
	if !mailFileExt.MatchString(ext) {
		ext = ".bin"
	}
	path, err := c.save(tmp.Name(), dir, ext)
	if err != nil {
		return fmt.Errorf("ateam mail file: %w", err)
	}
	fmt.Fprintln(ctx.Stdout, path)
	return nil
}

// save gives the downloaded file its final name. It links rather than renames
// because a link fails when the name is taken. Without --out the name is the
// message id, numbered when that file is already there.
func (c *mailFileKong) save(tmp, dir, ext string) (string, error) {
	if c.Out != "" {
		return c.Out, os.Link(tmp, c.Out)
	}
	path := filepath.Join(dir, c.ID+ext)
	for n := 2; ; n++ {
		err := os.Link(tmp, path)
		if !errors.Is(err, fs.ErrExist) || n > 100 {
			return path, err
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", c.ID, n, ext))
	}
}
