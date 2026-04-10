package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
	"zgo.at/jfmt"
	"zgo.at/zli"
)

//go:embed default.toml
var defaultConfig []byte

var usage = `
cmp-compress compares different compression tools.
https://github.com/arp242/cmp-compress

Commands:

    config     Print built-in config file and exit.

    compare    Compare compression tools; must have one or more files to
               compare as positional arguments. This outputs a JSON file that
               can be formatted with the fmt command.

               The entire input file is read in memory, and the compressed
               output is stored in memory as well. So you need enough memory to
               actually do this.

               Flags:

                   -s, -silent         Don't output progress to stderr.

                   -c, -config [path]  Use this configuration file instead of
                                       the built-in default.

                   -t, -tool [..]      Only run these tools, as identified by
                                       the TOML table headers in the config.
                                       Can be given more than once.

    fmt        Format a JSON file generated with the compare command.

               Flags:

                   -html     Output as HTML instead of text.
`[1:]

func main() {
	f := zli.NewFlags(os.Args)
	var (
		help = f.Bool(false, "h", "help")
	)
	zli.F(f.Parse(zli.AllowUnknown()))

	cmd, err := f.ShiftCommand("help", "config", "compare", "fmt")
	if help.Bool() || errors.Is(err, zli.ErrCommandNoneGiven{}) {
		fmt.Print(usage)
		return
	}
	zli.F(err)
	switch cmd {
	case "help":
		fmt.Print(usage)
	case "config":
		fmt.Print(string(defaultConfig))
	case "compare":
		var (
			config = f.String("", "c", "config")
			tools  = f.StringList(nil, "t", "tool")
			silent = f.Bool(!zli.IsTerminal(os.Stderr.Fd()), "s", "silent")
		)
		zli.F(f.Parse())
		if len(f.Args) == 0 {
			fmt.Println(usage)
			zli.Fatalf("need at least one file to compress")
		}
		compare(config.String(), tools.Strings(), silent.Bool(), f.Args)
	case "fmt":
		var (
			html = f.Bool(false, "html")
		)
		zli.F(f.Parse())

		in, err := zli.InputOrFile(f.Shift(), false)
		zli.F(err)
		defer in.Close()

		var r []fileResult
		err = json.NewDecoder(in).Decode(&r)
		zli.F(err)

		f := astext
		if html.Bool() {
			f = ashtml
		}
		f(os.Stdout, r)
	}
}

type (
	duration   struct{ time.Duration }
	fileResult struct {
		File  string       `json:"file"`
		Size  int          `json:"size"`
		Tools []toolResult `json:"tools"`
	}
	toolResult struct {
		Tool       string   `json:"tool"`
		Version    string   `json:"version"`
		Command    string   `json:"command"`
		Compress   []result `json:"compress"`
		Decompress []result `json:"decompress"`
	}
	result struct {
		Flags string   `json:"flags"`
		Size  int      `json:"size"`
		Time  duration `json:"time"`
		Utime duration `json:"utime"`
		Stime duration `json:"stime"`
		RSS   int64    `json:"rss"`
	}
)

func (d duration) Add(dd duration) duration     { return duration{d.Duration + dd.Duration} }
func (d duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }
func (d *duration) UnmarshalText(text []byte) error {
	dd, err := time.ParseDuration(string(text))
	if err == nil {
		d.Duration = dd
	}
	return err
}

func compare(config string, tools []string, stfu bool, files []string) {
	fp := io.NopCloser(bytes.NewReader(defaultConfig))
	if config != "" {
		var err error
		fp, err = os.Open(config)
		zli.F(err)
	}
	defer fp.Close()

	var cfg map[string]struct {
		Cmd        string   `toml:"cmd"`
		Decompress string   `toml:"decompress"`
		Default    string   `toml:"default"`
		Version    string   `toml:"version"`
		ReVersion  string   `toml:"re-version"`
		Compare    []string `toml:"compare"`
	}
	meta, err := toml.NewDecoder(fp).Decode(&cfg)
	if err != nil {
		if tomlErr, ok := errors.AsType[toml.ParseError](err); ok {
			zli.Fatalf("invalid TOML in %q: %s", config, strings.TrimPrefix(tomlErr.ErrorWithPosition(), "toml: error: "))
		}
		zli.F(err)
	}
	fp.Close()

	// Remove config options not in -tools (if given).
	if len(tools) > 0 {
		for k := range cfg {
			if !slices.Contains(tools, k) {
				delete(cfg, k)
			}
		}
	}

	tools = make([]string, 0, 4)
	for _, g := range meta.Keys() { // Loop in order given in the TOML file.
		if _, ok := cfg[g.String()]; ok {
			tools = append(tools, g.String())
		}
	}

	// Get versions first, as a sanity check that the commands actually work.
	versions := make(map[string]string)
	var total int
	for k, c := range cfg {
		v, err := getversion(c.Cmd, c.Version, c.ReVersion)
		zli.F(err)
		versions[k] = v
		total += len(c.Compare)
	}

	var all []fileResult
	for i, f := range files {
		in, err := os.ReadFile(f)
		zli.F(err)

		var tooltotal int
		for _, tool := range tools {
			tooltotal += len(cfg[tool].Compare)
		}

		fr := fileResult{
			File:  f,
			Size:  len(in),
			Tools: make([]toolResult, 0, len(tools)),
		}
		var j int
		for _, tool := range tools {
			cmds := cfg[tool]
			tr := toolResult{
				Tool:     tool,
				Version:  versions[tool],
				Command:  cmds.Cmd,
				Compress: make([]result, 0, len(cmds.Compare)),
			}
			for _, args := range cmds.Compare {
				if !stfu {
					fmt.Fprintf(os.Stderr, "\r\x1b[K file %q [%d/%d]  cmd %q [%d/%d]",
						f, i+1, len(files),
						tool+" "+args, j+1, tooltotal,
					)
				}

				compress, decompress, err := run(cmds.Cmd, args, cmds.Decompress, bytes.NewReader(in), len(in))
				if err != nil {
					continue
				}
				tr.Compress, tr.Decompress = append(tr.Compress, compress), append(tr.Decompress, decompress)
				j++
			}
			fr.Tools = append(fr.Tools, tr)
		}
		all = append(all, fr)
	}
	if !stfu {
		fmt.Fprintln(os.Stderr)
	}

	err = jfmt.NewFormatter(200, "", "    ").FormatValue(os.Stdout, all)
	zli.F(err)
}

func getversion(cmd, args, re string) (string, error) {
	out, err := exec.Command(cmd, strings.Fields(args)...).CombinedOutput()
	if err != nil {
		// "pixz -h" exits with code 2 :-/ This was already fixed (in 2020),
		// but there's been no release since. There's also a -V for the version
		// flag now (again, no release). Special-case this for now.
		if eErr, ok := errors.AsType[*exec.ExitError](err); cmd == "pixz" && ok && eErr.ExitCode() == 2 {
			err = nil
		}
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, out)
		}
	}
	if re == "" {
		return strings.ReplaceAll(string(bytes.TrimSpace(out)), "\n", ", "), nil
	}

	r, err := regexp.Compile(re)
	if err != nil {
		return "", err
	}
	f := r.FindStringSubmatch(string(out))
	if len(f) == 0 {
		return "", fmt.Errorf("re-version matched nothing in %q", string(out))
	}
	m := f[len(f)-1]
	if !strings.HasPrefix(m, cmd) {
		m = cmd + " " + m
	}
	return m, nil
}

func run(c, args, de string, in io.Reader, l int) (result, result, error) {
	args = strings.ReplaceAll(args, "%d", strconv.Itoa(l))
	var (
		compressed = new(bytes.Buffer)
		stderr     = new(bytes.Buffer)
	)
	cmd := exec.Command(c, strings.Fields(args)...)
	cmd.Stdin = in
	cmd.Stdout = compressed
	cmd.Stderr = stderr
	start := time.Now()
	err := cmd.Run()
	if err != nil {
		return result{}, result{}, fmt.Errorf(`running "%s %s": %w: %s`, cmd, args, err, stderr)
	}

	sys := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	compress := result{
		Flags: args,
		Size:  compressed.Len(),
		Time:  duration{time.Since(start)},
		Utime: duration{time.Duration(sys.Utime.Sec)*time.Second + time.Duration(sys.Utime.Usec)*time.Microsecond},
		Stime: duration{time.Duration(sys.Stime.Sec)*time.Second + time.Duration(sys.Stime.Usec)*time.Microsecond},
		RSS:   sys.Maxrss,
	}

	cmd = exec.Command(c, strings.Fields(de)...)
	cmd.Stdin = compressed
	cmd.Stdout = io.Discard
	cmd.Stderr = stderr
	start = time.Now()
	err = cmd.Run()
	if err != nil {
		return result{}, result{}, fmt.Errorf(`running "%s %s": %w: %s`, cmd, args, err, stderr)
	}

	sys = cmd.ProcessState.SysUsage().(*syscall.Rusage)
	decompress := result{
		Flags: de,
		Time:  duration{time.Since(start)},
		Utime: duration{time.Duration(sys.Utime.Sec)*time.Second + time.Duration(sys.Utime.Usec)*time.Microsecond},
		Stime: duration{time.Duration(sys.Stime.Sec)*time.Second + time.Duration(sys.Stime.Usec)*time.Microsecond},
		RSS:   sys.Maxrss,
	}

	return compress, decompress, nil
}
