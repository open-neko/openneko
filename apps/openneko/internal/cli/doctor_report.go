package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/diagreport"
	"github.com/open-neko/neko/apps/openneko/internal/ownonly"
	"github.com/open-neko/neko/apps/openneko/internal/version"
)

const (
	reportLogLines = 20
	reportLogTail  = 400
)

var logProblem = regexp.MustCompile(`(?i)\b(error|fail(ed|ure)?|panic|fatal)\b`)

// withDoctorReport adds --report to doctor: the doctor results and the part
// that web knows go through one redaction pass into a file.
func withDoctorReport(cmd *cobra.Command) *cobra.Command {
	var path string
	cmd.Flags().StringVar(&path, "report", "", "Write a diagnosis report with no secrets to this file (default: a new file in this folder). Read it before you send it.")
	cmd.Flags().Lookup("report").NoOptDefVal = "auto"
	run, check := cmd.RunE, cmd.Args
	cmd.Args = func(c *cobra.Command, args []string) error {
		if path == "auto" && len(args) == 1 {
			return nil
		}
		if check == nil {
			return nil
		}
		return check(c, args)
	}
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if path == "" {
			return run(c, args)
		}
		if path == "auto" && len(args) == 1 {
			path, args = args[0], nil
		}
		return writeDoctorReport(c, args, run, path, time.Now())
	}
	return cmd
}

func writeDoctorReport(c *cobra.Command, args []string, run func(*cobra.Command, []string) error, path string, now time.Time) error {
	out := c.OutOrStdout()
	var doctor bytes.Buffer
	c.SetOut(&doctor)
	runErr := run(c, args)
	c.SetOut(out)

	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	rep := diagreport.NewSalt(salt)
	ctx, cancel := context.WithTimeout(c.Context(), time.Minute)
	defer cancel()
	if sections, err := webDiagnosis(ctx, webAdminSocket(), salt); err == nil {
		rep.Merge(sections)
	} else {
		rep.Add("OpenNeko", "created", now.UTC().Format(time.RFC3339))
		rep.Add("OpenNeko", "version", version.Version)
		rep.Add("OpenNeko", "operating system", runtime.GOOS)
		rep.Add("OpenNeko", "architecture", runtime.GOARCH)
		rep.Add("OpenNeko", "web", "OpenNeko web did not answer, so this report holds only the doctor results and the logs")
	}
	for _, line := range strings.Split(doctor.String(), "\n") {
		if strings.TrimSpace(line) != "" {
			rep.Add("Doctor", "doctor", line)
		}
	}
	if ExitCodeFor(runErr) != 0 {
		rep.Add("Doctor", "doctor", "doctor found at least one problem")
	}
	if runErr != nil {
		if msg := runErr.Error(); msg != "" {
			rep.Add("Doctor", "doctor", "doctor stopped: "+msg)
		}
	}
	for _, line := range logProblems(nativeLogFiles()) {
		rep.Add("Logs", "log", line)
	}
	if path == "auto" {
		path = "openneko-diagnosis-" + now.UTC().Format("20060102-150405") + ".txt"
	}
	if err := writeOwnOnly(path, []byte(rep.Text())); err != nil {
		return err
	}
	abs, _ := filepath.Abs(path)
	if abs == "" {
		abs = path
	}
	fmt.Fprintf(out, "The diagnosis report is in %s.\nRead all of it before you send it. OpenNeko sent it nowhere.\n", abs)
	return nil
}

func writeOwnOnly(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := ownonly.Set(path); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func webDiagnosis(ctx context.Context, socket string, salt []byte) ([]diagreport.Section, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://web/admin/diagnosis?salt="+hex.EncodeToString(salt), nil)
	if err != nil {
		return nil, err
	}
	res, err := webAdminClient(socket).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("web answered HTTP %d", res.StatusCode)
	}
	var body struct {
		Sections []diagreport.Section `json:"sections"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return body.Sections, nil
}

func nativeLogFiles() []string {
	if _, ok := nativeInstall(); !ok {
		return nil
	}
	layout := nativeLayout()
	files, _ := filepath.Glob(filepath.Join(layout.Logs(), "*.log"))
	return append(files, layout.Log("serve"))
}

// logProblems keeps the last lines that name an error, at most
// reportLogLines, from the tail of each log.
func logProblems(files []string) []string {
	sort.Strings(files)
	var found []string
	for _, file := range files {
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		var tail []string
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			tail = append(tail, sc.Text())
			if len(tail) > reportLogTail {
				tail = tail[1:]
			}
		}
		_ = f.Close()
		name := strings.TrimSuffix(filepath.Base(file), ".log")
		for _, line := range tail {
			if logProblem.MatchString(line) {
				found = append(found, name+": "+line)
			}
		}
	}
	if len(found) > reportLogLines {
		found = found[len(found)-reportLogLines:]
	}
	return found
}
