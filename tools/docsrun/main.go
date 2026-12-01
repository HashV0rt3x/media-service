// Command docsrun runs every curl example of the generated documentation page against a running
// stack and checks the documented HTTP status (CI job "docs-e2e"). Examples run in their
// documented order; values they capture (ids, upload URLs) feed the later ones.
//
//	BASE_URL=… API_KEY=… COMPAT_API=… COMPAT_UPLOADER=… PLAYER=… COMPAT_TOKEN=… \
//	  go run ./tools/docsrun -page docs-site/integration.html -files ./testfiles
//
// -files must contain the files the examples upload: lesson.mp4, lesson.uz.srt, lesson.ru.m4a;
// or -map names them (copied into a temporary directory), as `make docs-e2e` does:
//
//	-map lesson.mp4=testdata/docs_lesson.mp4,lesson.uz.srt=testdata/docs_lesson.uz.srt,…
//
// Development and CI stacks only: the examples create and delete data.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type wait struct {
	Path    string   `json:"path"`
	Until   []string `json:"until"`
	Seconds int      `json:"seconds"`
}

type example struct {
	ID      string            `json:"id"`
	Order   int               `json:"order"`
	Expect  int               `json:"expect"`
	Capture map[string]string `json:"capture"`
	Wait    *wait             `json:"wait"`
	cmd     string
}

var (
	blockRe = regexp.MustCompile(`<pre data-run="([^"]*)" data-cmd="([^"]*)">`)
	varRe   = regexp.MustCompile(`\{\{([A-Z][A-Z0-9_]*)\}\}`)
	// safeValue is what a substituted value may contain: the commands run in bash, and captured
	// values come from server responses, so no quotes, spaces, $, backticks or separators.
	safeValue = regexp.MustCompile(`^[A-Za-z0-9._:/?=&%+@,~-]+$`)
)

func main() {
	pagePath := flag.String("page", "docs-site/integration.html", "generated page")
	files := flag.String("files", ".", "directory with lesson.mp4, lesson.uz.srt, lesson.ru.m4a")
	only := flag.String("only", "", "run only examples whose id starts with this prefix (native., compat.)")
	mapping := flag.String("map", "", "name=path,… files copied into a temporary -files directory")
	flag.Parse()
	if *mapping != "" {
		tmp, err := mapFiles(*mapping)
		if err != nil {
			os.Exit(fail("%v", err))
		}
		code := run(*pagePath, tmp, *only)
		_ = os.RemoveAll(tmp)
		os.Exit(code)
	}
	os.Exit(run(*pagePath, *files, *only))
}

func run(pagePath, files, only string) int {
	page, err := os.ReadFile(pagePath) // #nosec G304 -- operator-chosen page
	if err != nil {
		return fail("%v", err)
	}
	var exs []example
	for _, m := range blockRe.FindAllStringSubmatch(string(page), -1) {
		var e example
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &e); err != nil {
			return fail("bad data-run: %v", err)
		}
		e.cmd = html.UnescapeString(m[2])
		if only == "" || strings.HasPrefix(e.ID, only) || (strings.HasPrefix(only, "native") && strings.HasPrefix(e.ID, "audio.")) {
			exs = append(exs, e)
		}
	}
	if len(exs) == 0 {
		return fail("no runnable examples found in %s", pagePath)
	}
	sort.SliceStable(exs, func(i, j int) bool { return exs[i].Order < exs[j].Order })
	vars := map[string]string{}
	for _, k := range []string{"BASE_URL", "API_KEY", "COMPAT_API", "COMPAT_UPLOADER", "PLAYER", "COMPAT_TOKEN"} {
		vars[k] = strings.TrimRight(os.Getenv(k), "/")
	}
	dir, err := filepath.Abs(files)
	if err != nil {
		return fail("%v", err)
	}
	failed := 0
	for i, e := range exs {
		status, body, hdr, err := runOne(e, vars, dir)
		mark := "ok  "
		if err != nil || status != e.Expect {
			mark = "FAIL"
			failed++
		}
		fmt.Printf("%s %3d/%d %-32s → %d (want %d)", mark, i+1, len(exs), e.ID, status, e.Expect)
		if err != nil {
			fmt.Printf("  error: %v", err)
		} else if status != e.Expect {
			fmt.Printf("  body: %.300s", body)
		}
		fmt.Println()
		if err != nil || status != e.Expect {
			continue
		}
		for name, from := range e.Capture {
			v, cerr := capture(from, body, hdr)
			if cerr != nil {
				fmt.Printf("FAIL     capture %s from %s: %v\n", name, from, cerr)
				failed++
				continue
			}
			vars[name] = v
		}
	}
	fmt.Printf("%d examples, %d failed\n", len(exs), failed)
	if failed > 0 {
		return 1
	}
	return 0
}

// mapFiles copies name=path pairs into a new temporary directory and returns it.
func mapFiles(spec string) (string, error) {
	dir, err := os.MkdirTemp("", "docsrun-files-")
	if err != nil {
		return "", err
	}
	for _, pair := range strings.Split(spec, ",") {
		name, src, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok || name == "" || name != filepath.Base(name) {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("-map: bad entry %q (want name=path)", pair)
		}
		b, err := os.ReadFile(src) // #nosec G304 -- operator-provided test file
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), b, 0o600) // #nosec G703 -- name is a bare file name (checked above)
		}
		if err != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("-map %s: %w", name, err)
		}
	}
	return dir, nil
}

// fail reports a usage or input error; the exit code is 2.
func fail(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "docsrun: "+format+"\n", a...)
	return 2
}

// runOne substitutes the variables and runs the command (repeating it while a wait condition
// is not met). curl writes the body and headers to files; stdout is the status code.
func runOne(e example, vars map[string]string, dir string) (int, []byte, map[string]string, error) {
	cmd, err := substitute(e.cmd, vars)
	if err != nil {
		return 0, nil, nil, err
	}
	tmp, err := os.MkdirTemp("", "docsrun-")
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	bodyF, hdrF := filepath.Join(tmp, "body"), filepath.Join(tmp, "headers")
	instr := strings.Replace(cmd, "curl", `curl -sS -o "`+bodyF+`" -D "`+hdrF+`" -w '%{http_code}'`, 1)
	deadline := time.Now()
	if e.Wait != nil {
		deadline = deadline.Add(time.Duration(e.Wait.Seconds) * time.Second)
	}
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		c := exec.CommandContext(ctx, "bash", "-c", instr) // #nosec G204 -- our own generated examples
		c.Dir = dir
		out, err := c.Output()
		cancel()
		if err != nil {
			return 0, nil, nil, fmt.Errorf("curl: %w", err)
		}
		status, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		body, _ := os.ReadFile(bodyF) // #nosec G304 -- our temp file
		hdr := readHeaders(hdrF)
		if e.Wait == nil || status != e.Expect {
			return status, body, hdr, nil
		}
		v, _ := capture(e.Wait.Path, body, hdr)
		for _, u := range e.Wait.Until {
			if v == u {
				return status, body, hdr, nil
			}
		}
		if v == "failed" || v == "error" || v == "aborted" {
			return status, body, hdr, fmt.Errorf("%s became %q", e.Wait.Path, v)
		}
		if time.Now().After(deadline) {
			return status, body, hdr, fmt.Errorf("%s still %q after %ds", e.Wait.Path, v, e.Wait.Seconds)
		}
		time.Sleep(2 * time.Second)
	}
}

// substitute fills {{VAR}} placeholders; every value must be present and shell-safe.
func substitute(cmd string, vars map[string]string) (string, error) {
	var missing, unsafe []string
	out := varRe.ReplaceAllStringFunc(cmd, func(m string) string {
		name := varRe.FindStringSubmatch(m)[1]
		v, ok := vars[name]
		switch {
		case !ok || v == "":
			missing = append(missing, name)
		case !safeValue.MatchString(v):
			unsafe = append(unsafe, name)
			return ""
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("no value for %v", missing)
	}
	if len(unsafe) > 0 {
		return "", fmt.Errorf("unsafe characters in %v", unsafe)
	}
	return out, nil
}

func readHeaders(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path) // #nosec G304 -- our temp file
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok {
			out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return out
}

// capture reads "header:Name" or a dotted JSON path ("data.id", "video.id").
func capture(from string, body []byte, hdr map[string]string) (string, error) {
	if name, ok := strings.CutPrefix(from, "header:"); ok {
		v := hdr[strings.ToLower(name)]
		if v == "" {
			return "", fmt.Errorf("no %s header", name)
		}
		return v, nil
	}
	var cur any
	if err := json.Unmarshal(body, &cur); err != nil {
		return "", fmt.Errorf("body is not JSON")
	}
	for _, part := range strings.Split(from, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", fmt.Errorf("no %s", from)
		}
		cur = m[part]
	}
	switch v := cur.(type) {
	case string:
		return v, nil
	case nil:
		return "", fmt.Errorf("no %s", from)
	default:
		return fmt.Sprint(v), nil
	}
}
