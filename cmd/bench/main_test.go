package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itbm/bench/internal/clock"
	"github.com/itbm/bench/internal/config"
	"github.com/itbm/bench/internal/layout"
	"github.com/itbm/bench/internal/platform"
	"github.com/itbm/bench/internal/term"
	"github.com/itbm/bench/internal/windows"
	"github.com/itbm/bench/internal/workspace"
)

// runBench runs bench with args and returns its exit status and output.
func runBench(t *testing.T, args ...string) (status int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = run(args, &out, &errOut)
	return status, out.String(), errOut.String()
}

// writeConfig writes a config file called name in a new folder.
func writeConfig(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const badConfig = `
[settings]
new_windows = "somewhere"

[shortcuts]
jump = "hyper+j"

[[tab]]
name = "Comms"
layout = "sideways"

[[tab]]
name = "Code"
layout = "single"

  [[tab.pane]]
  items = [{ web = "http://example.com" }]
`

// olderShortcuts is the [shortcuts] table of a file written before last_tab
// and send_to_tab_modifiers existed. It gives their defaults to other
// fields, so Parse turns them off.
const olderShortcuts = `
[shortcuts]
jump = "ctrl+alt+shift+1"
next_window = "ctrl+alt+` + "`" + `"

[[tab]]
name = "Comms"
layout = "single"
`

func TestCheckConfig(t *testing.T) {
	good := writeConfig(t, "config.toml", string(config.ExampleTOML()))
	bad := writeConfig(t, "config.toml", badConfig)
	syntax := writeConfig(t, "config.toml", "[settings]\ngap = \n")
	older := writeConfig(t, "config.toml", olderShortcuts)
	olderBad := writeConfig(t, "config.toml", "[settings]\nbogus_setting = 1\n"+olderShortcuts)
	missing := filepath.Join(t.TempDir(), "config.toml")
	tests := []struct {
		name       string
		args       []string
		status     int
		stdout     []string // Every line, in order.
		stderrHas  string
		stdoutHas  string
		stdoutNone bool
	}{
		{name: "fine", args: []string{"check-config", "--config", good}, status: 0,
			stdout: []string{good + " is fine."}},
		{name: "problems", args: []string{"check-config", "--config", bad}, status: 1,
			stdout: []string{
				`settings.new_windows: must be app-pane, focused-pane, or float, not "somewhere"`,
				`tab "Comms": layout: "sideways" isn't a preset; use single, side, main-side, three, top-bottom, or grid`,
				`tab "Code": pane[1].items[1].web: "http://example.com" isn't an https address; http is only for this Mac, such as "http://localhost:3000"`,
				`shortcuts.jump: "hyper" isn't a modifier; use ctrl, alt, shift, or cmd`,
			},
			stderrHas: "has 4 problems."},
		// The shortcuts that Parse turns off aren't clashes, whatever other
		// problems the file has.
		{name: "older shortcuts", args: []string{"check-config", "--config", older}, status: 0,
			stdout: []string{older + " is fine."}},
		{name: "older shortcuts with another problem", args: []string{"check-config", "--config", olderBad}, status: 1,
			stdout:    []string{"settings.bogus_setting: unknown field (line 2, column 1)"},
			stderrHas: "has 1 problem."},
		{name: "syntax error", args: []string{"check-config", "--config", syntax}, status: 1,
			stdoutHas: "settings.gap", stderrHas: "has 1 problem."},
		{name: "missing", args: []string{"check-config", "--config", missing}, status: 1,
			stderrHas: "there's no config file at " + missing, stdoutNone: true},
		{name: "argument", args: []string{"check-config", "extra"}, status: 2,
			stderrHas: `unexpected argument "extra"`, stdoutNone: true},
		{name: "unknown flag", args: []string{"check-config", "--nope"}, status: 2,
			stderrHas: "flag provided but not defined: -nope", stdoutNone: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, stdout, stderr := runBench(t, tt.args...)
			if status != tt.status {
				t.Errorf("status = %d, want %d\nstdout: %s\nstderr: %s", status, tt.status, stdout, stderr)
			}
			if tt.stdout != nil {
				if got := lines(stdout); !slices.Equal(got, tt.stdout) {
					t.Errorf("stdout:\n%s\nwant lines like:\n%s", stdout, strings.Join(tt.stdout, "\n"))
				}
			}
			if tt.stdoutHas != "" && !strings.Contains(stdout, tt.stdoutHas) {
				t.Errorf("stdout = %q, want it to mention %q", stdout, tt.stdoutHas)
			}
			if tt.stdoutNone && stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
			if tt.stderrHas != "" && !strings.Contains(stderr, tt.stderrHas) {
				t.Errorf("stderr = %q, want it to mention %q", stderr, tt.stderrHas)
			}
		})
	}
}

func TestCheckConfigUsesTheSupportFolder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BENCH_HOME", dir)
	path := filepath.Join(dir, config.ConfigFile)
	if err := os.WriteFile(path, config.ExampleTOML(), 0o644); err != nil {
		t.Fatal(err)
	}
	status, stdout, _ := runBench(t, "check-config")
	if status != 0 || strings.TrimSpace(stdout) != path+" is fine." {
		t.Errorf("check-config = %d %q, want 0 and %q", status, stdout, path+" is fine.")
	}
	if _, err := os.Stat(filepath.Join(dir, config.StateFile)); err == nil {
		t.Error("check-config wrote state.json")
	}
}

func TestCheckConfigWritesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BENCH_HOME", dir)
	if status, _, _ := runBench(t, "check-config"); status != 1 {
		t.Errorf("check-config with no config.toml = %d, want 1", status)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("check-config wrote %v", entries)
	}
}

func TestLayout(t *testing.T) {
	path := writeConfig(t, "config.toml", string(config.ExampleTOML()))
	// earlier is the example config as an earlier version of Bench wrote
	// it, with compact_below = 1800, so that the laptop is compact.
	earlier := writeConfig(t, "earlier.toml", strings.Replace(string(config.ExampleTOML()),
		fmt.Sprintf("compact_below = %d ", config.DefaultCompactBelow), "compact_below = 1800 ", 1))
	monitor := []string{"layout", "--width", "2560", "--height", "1415", "--config", path}
	laptop := []string{"layout", "--width", "1512", "--height", "949", "--y", "33", "--config", path}
	tests := []struct {
		name   string
		args   []string
		config string // The config file, if not path.
		class  layout.SizeClass
		frames map[string][]layout.Rect
		panes  map[string][][]string // Each displayed pane's items.
	}{
		{
			name:  "monitor",
			args:  monitor,
			class: layout.Wide,
			frames: map[string][]layout.Rect{
				"Comms":    {{X: 4, Y: 29, W: 1146, H: 1407}, {X: 1154, Y: 29, W: 1402, H: 1407}},
				"Code":     {{X: 4, Y: 29, W: 1657, H: 1407}, {X: 1665, Y: 29, W: 891, H: 1407}},
				"Research": {{X: 4, Y: 29, W: 1530, H: 1407}, {X: 1538, Y: 29, W: 1018, H: 1407}},
			},
			panes: map[string][][]string{
				"Comms": {{"w1"}, {"w2"}},
				"Code":  {{"w3", "w4"}, {"w5"}},
			},
		},
		{
			// The default compact_below, 1,280 pt, is narrower than the
			// laptop's screen, so its tabs are side by side.
			name:  "laptop",
			args:  laptop,
			class: layout.Wide,
			frames: map[string][]layout.Rect{
				"Comms":    {{X: 4, Y: 37, W: 675, H: 941}, {X: 683, Y: 37, W: 825, H: 941}},
				"Code":     {{X: 4, Y: 37, W: 976, H: 941}, {X: 984, Y: 37, W: 524, H: 941}},
				"Research": {{X: 4, Y: 37, W: 901, H: 941}, {X: 909, Y: 37, W: 599, H: 941}},
			},
			panes: map[string][][]string{
				"Comms":    {{"w1"}, {"w2"}},
				"Research": {{"w6"}, {"w7"}},
			},
		},
		{
			name:   "laptop with an earlier compact_below",
			args:   append(slices.Clone(laptop[:len(laptop)-1]), earlier),
			config: earlier,
			class:  layout.Compact,
			frames: map[string][]layout.Rect{
				// The "tabs" view's pane has the gap above it, as other
				// panes have, for its header.
				"Comms":    {{X: 4, Y: 37, W: 1504, H: 941}},
				"Code":     {{X: 4, Y: 37, W: 1504, H: 610}, {X: 4, Y: 651, W: 1504, H: 327}},
				"Research": {{X: 4, Y: 37, W: 1504, H: 941}},
			},
			panes: map[string][][]string{
				"Comms":    {{"w1", "w2"}},
				"Research": {{"w6", "w7"}},
			},
		},
		{
			name:  "forced compact",
			args:  append(slices.Clone(monitor), "--compact"),
			class: layout.Compact,
			frames: map[string][]layout.Rect{
				"Code": {{X: 4, Y: 29, W: 2552, H: 913}, {X: 4, Y: 946, W: 2552, H: 490}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := layoutOutput(t, tt.args...)
			if report.SizeClass != tt.class {
				t.Errorf("size class = %q, want %q", report.SizeClass, tt.class)
			}
			want := path
			if tt.config != "" {
				want = tt.config
			}
			if report.Gap != 4 || report.Config != want {
				t.Errorf("gap %v, config %q; want 4 and %q", report.Gap, report.Config, want)
			}
			tabs := map[string]tabLayout{}
			for _, tab := range report.Tabs {
				tabs[tab.Name] = tab
				if tab.SizeClass != tt.class {
					t.Errorf("%s: size class = %q, want %q", tab.Name, tab.SizeClass, tt.class)
				}
			}
			for name, want := range tt.frames {
				var got []layout.Rect
				for _, f := range tabs[name].Frames {
					got = append(got, f.Rect)
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s frames = %v, want %v", name, got, want)
				}
			}
			for name, want := range tt.panes {
				var got [][]string
				for _, p := range layout.Leaves(tabs[name].Root) {
					got = append(got, p.Items)
				}
				if !slices.EqualFunc(got, want, slices.Equal) {
					t.Errorf("%s panes = %v, want %v", name, got, want)
				}
			}
		})
	}
}

func TestLayoutDescribesItemsAndIDs(t *testing.T) {
	path := writeConfig(t, "config.toml", string(config.ExampleTOML()))
	report := layoutOutput(t, "layout", "--width", "2560", "--height", "1415", "--config", path)
	code := report.Tabs[1]
	if code.Name != "Code" || code.SmallScreens != "stack" {
		t.Fatalf("second tab = %q (%q), want Code (stack)", code.Name, code.SmallScreens)
	}
	want := map[string]string{"w3": "dev.zed.Zed", "w4": "com.microsoft.VSCode", "w5": "Terminal: ~/code"}
	for id, what := range want {
		if code.Items[id] != what {
			t.Errorf("Code item %s = %q, want %q", id, code.Items[id], what)
		}
	}
	if got := report.Tabs[0].Items["w1"]; got != "Slack — https://app.slack.com/client" {
		t.Errorf("Comms item w1 = %q, want Slack and its address", got)
	}
	// Items are numbered first (w1 to w7), then each tab's panes and split.
	if code.Root.ID != "s13" || code.Frames[0].ID != "p11" || code.Frames[1].ID != "p12" {
		t.Errorf("Code tree %s with panes %v; want split s13 and panes p11 and p12", code.Root.ID, code.Frames)
	}
}

// TestLayoutUsesTheAppsIDs checks that bench layout names splits, panes,
// and items as the app does when it starts from the same config.
func TestLayoutUsesTheAppsIDs(t *testing.T) {
	dir := t.TempDir()
	cfgText := string(config.ExampleTOML()) + `
[[tab]]
name = "Docs"
layout = "grid"

  [[tab.pane]]
  items = [{ app = "md.obsidian", title = "Notes" }]
`
	path := filepath.Join(dir, config.ConfigFile)
	if err := os.WriteFile(path, []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := workspace.New(workspace.Options{
		Platform: platform.NewFake(clock.NewFake(time.Time{})),
		NewTerms: func(cb term.Callbacks) term.Host { return term.NewEcho(cb) },
		Dir:      dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	view := e.View()

	report := layoutOutput(t, "layout", "--width", "2560", "--height", "1415", "--config", path)
	if len(report.Tabs) != len(view.Tabs) {
		t.Fatalf("layout has %d tabs, the app %d", len(report.Tabs), len(view.Tabs))
	}
	for i, tab := range report.Tabs {
		got, _ := json.Marshal(tab.Root)
		want, _ := json.Marshal(view.Tabs[i].Root)
		if !bytes.Equal(got, want) {
			t.Errorf("%s tree:\n got %s\nwant %s (the app's)", tab.Name, got, want)
		}
	}
}

func TestLayoutWithoutAConfig(t *testing.T) {
	t.Setenv("BENCH_HOME", t.TempDir())
	status, stdout, stderr := runBench(t, "layout", "--width", "2560", "--height", "1415")
	if status != 0 || !strings.Contains(stderr, "default config") {
		t.Fatalf("layout = %d, stderr %q; want 0 and a note about the default config", status, stderr)
	}
	var report layoutReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil || len(report.Tabs) != 1 {
		t.Errorf("layout printed %d tabs (%v), want the default config's 1", len(report.Tabs), err)
	}
}

func TestLayoutWithAMissingConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "typo.toml")
	status, stdout, stderr := runBench(t, "layout", "--width", "2560", "--height", "1415", "--config", missing)
	if status != 1 || stdout != "" || !strings.Contains(stderr, "there's no config file at "+missing) {
		t.Errorf("layout --config %s = %d %q %q; want 1, no output, and that the file is missing", missing, status, stdout, stderr)
	}
}

func TestLayoutRefusesABadConfig(t *testing.T) {
	path := writeConfig(t, "config.toml", badConfig)
	status, stdout, stderr := runBench(t, "layout", "--width", "2560", "--height", "1415", "--config", path)
	if status != 1 || stdout != "" || !strings.Contains(stderr, "run bench check-config") {
		t.Errorf("layout = %d %q %q; want 1, no output, and a pointer to check-config", status, stdout, stderr)
	}
}

// shortcutProblem is the default config with a [shortcuts] problem, which
// the app reports in its status bar and runs with.
func shortcutProblem(t *testing.T) string {
	t.Helper()
	text := strings.Replace(string(config.ExampleTOML()), `jump = "ctrl+alt+space"`, `jump = "ctrl+alt+spacey"`, 1)
	if !strings.Contains(text, "spacey") {
		t.Fatal("the example config has no jump shortcut to change")
	}
	return writeConfig(t, "config.toml", text)
}

func TestLayoutWarnsAboutShortcuts(t *testing.T) {
	path := shortcutProblem(t)
	status, stdout, stderr := runBench(t, "layout", "--width", "2560", "--height", "1415", "--config", path)
	if status != 0 {
		t.Fatalf("layout = %d %q; want 0, as the app runs with this config", status, stderr)
	}
	if !strings.Contains(stderr, "shortcuts.jump") || !strings.Contains(stderr, "which bench layout doesn't use") {
		t.Errorf("stderr = %q, want the shortcut's problem as a warning", stderr)
	}
	var report layoutReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil || len(report.Tabs) != 3 {
		t.Errorf("layout printed %d tabs (%v), want the config's 3", len(report.Tabs), err)
	}
	// check-config still reports it.
	if status, stdout, _ := runBench(t, "check-config", "--config", path); status != 1 || !strings.Contains(stdout, "shortcuts.jump") {
		t.Errorf("check-config = %d %q, want 1 and the shortcut's problem", status, stdout)
	}
}

func layoutOutput(t *testing.T, args ...string) layoutReport {
	t.Helper()
	status, stdout, stderr := runBench(t, args...)
	if status != 0 {
		t.Fatalf("%v = %d: %s", args, status, stderr)
	}
	var report layoutReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("output isn't JSON: %v\n%s", err, stdout)
	}
	return report
}

func TestArgumentErrors(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		status    int
		stdoutHas string
		stderrHas string
	}{
		{"unknown command", []string{"frobnicate"}, 2, "", `there's no command "frobnicate"`},
		{"layout without a size", []string{"layout"}, 2, "", "give a positive --width and --height"},
		{"layout with a bad width", []string{"layout", "--width", "wide", "--height", "9"}, 2, "", "invalid value"},
		{"layout without end", []string{"layout", "--width", "Inf", "--height", "9"}, 2, "", "give a positive --width and --height"},
		{"layout from no number", []string{"layout", "--width", "9", "--height", "9", "--y", "NaN"}, 2, "", "give --y in points"},
		{"layout with an argument", []string{"layout", "--width", "9", "--height", "9", "Code"}, 2, "", `unexpected argument "Code"`},
		{"arrange without a tab", []string{"arrange"}, 2, "", "name one tab"},
		{"arrange with two tabs", []string{"arrange", "Code", "Comms"}, 2, "", "name one tab"},
		{"watchdog without a folder", []string{"watchdog"}, 2, "", "give the support folder with --dir"},
		{"restore with an argument", []string{"restore", "now"}, 2, "", `unexpected argument "now"`},
		{"version with an argument", []string{"version", "now"}, 2, "", `unexpected argument "now"`},
		{"help for two commands", []string{"help", "layout", "arrange"}, 2, "", "name one command"},
		{"help for nothing", []string{"help", "nope"}, 2, "", `there's no command "nope"`},
		{"help", []string{"help"}, 0, "bench layout --width w --height h", ""},
		{"help for a command", []string{"help", "layout"}, 0, "-width", ""},
		{"help for the app", []string{"help", "bench"}, 0, "Usage: bench [flags]", ""},
		{"-h", []string{"check-config", "-h"}, 0, "Usage: bench check-config [--config path]", ""},
		{"--help", []string{"arrange", "--help"}, 0, "Usage: bench arrange <tab> [--config path]", ""},
		{"version", []string{"version"}, 0, "bench ", ""},
		{"top-level -h", []string{"-h"}, 0, "bench check-config [--config path]", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, stdout, stderr := runBench(t, tt.args...)
			if status != tt.status {
				t.Errorf("status = %d, want %d\nstdout: %s\nstderr: %s", status, tt.status, stdout, stderr)
			}
			if tt.stdoutHas != "" && !strings.Contains(stdout, tt.stdoutHas) {
				t.Errorf("stdout = %q, want it to contain %q", stdout, tt.stdoutHas)
			}
			if tt.stderrHas != "" && !strings.Contains(stderr, tt.stderrHas) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.stderrHas)
			}
			if tt.status == exitUsage && tt.name != "unknown command" && !strings.Contains(stderr, "Usage") &&
				!strings.HasPrefix(tt.name, "help") {
				t.Errorf("stderr = %q, want the command's usage after a usage error", stderr)
			}
		})
	}
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		args   []string
		rest   []string
		config string
	}{
		{[]string{"Code", "--config", "x.toml"}, []string{"Code"}, "x.toml"},
		{[]string{"--config", "x.toml", "Code"}, []string{"Code"}, "x.toml"},
		{[]string{"Code", "Comms"}, []string{"Code", "Comms"}, ""},
		{[]string{"--", "--config"}, []string{"--config"}, ""},
		{[]string{"Code", "--", "-x"}, []string{"Code", "-x"}, ""},
		// A flag's value can be --, which then ends nothing.
		{[]string{"--config", "--", "Code", "--config=x.toml"}, []string{"Code"}, "x.toml"},
		{[]string{"--config", "--", "--", "--config"}, []string{"--config"}, "--"},
		{nil, nil, ""},
	}
	for _, tt := range tests {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		cfg := fs.String("config", "", "")
		rest, err := parseArgs(fs, tt.args)
		if err != nil || !slices.Equal(rest, tt.rest) || *cfg != tt.config {
			t.Errorf("parseArgs(%q) = %q, config %q, %v; want %q, config %q", tt.args, rest, *cfg, err, tt.rest, tt.config)
		}
	}
}

func TestAppArgs(t *testing.T) {
	got := appArgs([]string{"-psn_0_12345", "--port", "9000"})
	if want := []string{"--port", "9000"}; !slices.Equal(got, want) {
		t.Errorf("appArgs = %q, want %q", got, want)
	}
}

func TestPrepareArrange(t *testing.T) {
	c := &cli{stdout: io.Discard, stderr: io.Discard}
	named := writeConfig(t, "config.toml", string(config.ExampleTOML()))
	other := writeConfig(t, "test.toml", string(config.ExampleTOML()))

	setup, err := prepareArrange(c, "code", named)
	if err != nil || setup.Dir != filepath.Dir(named) || setup.Temporary {
		t.Errorf("prepareArrange(config.toml) = %+v, %v; want its own folder", setup, err)
	}

	setup, err = prepareArrange(c, "Code", other)
	if err != nil || !setup.Temporary {
		t.Fatalf("prepareArrange(test.toml) = %+v, %v; want a temporary copy", setup, err)
	}
	defer os.RemoveAll(setup.Dir)
	copied, err := os.ReadFile(filepath.Join(setup.Dir, config.ConfigFile))
	if err != nil || !bytes.Equal(copied, config.ExampleTOML()) {
		t.Errorf("the temporary config.toml = %v; want a copy of test.toml", err)
	}

	if _, err := prepareArrange(c, "Mail", named); err == nil || !strings.Contains(err.Error(), "Comms, Code, Research") {
		t.Errorf("prepareArrange(Mail) = %v, want an error listing the tabs", err)
	}
	bad := writeConfig(t, "config.toml", badConfig)
	if _, err := prepareArrange(c, "Code", bad); err == nil || !strings.Contains(err.Error(), "check-config") {
		t.Errorf("prepareArrange(bad config) = %v, want an error pointing to check-config", err)
	}

	var stderr bytes.Buffer
	warned := &cli{stdout: io.Discard, stderr: &stderr}
	shortcuts := shortcutProblem(t)
	if setup, err := prepareArrange(warned, "Code", shortcuts); err != nil || setup.Dir != filepath.Dir(shortcuts) {
		t.Errorf("prepareArrange(a [shortcuts] problem) = %+v, %v; want to go ahead, as the app does", setup, err)
	}
	if !strings.Contains(stderr.String(), "shortcuts.jump") {
		t.Errorf("stderr = %q, want the shortcut's problem as a warning", stderr.String())
	}
}

func TestRestoreParked(t *testing.T) {
	parked := windows.ParkedFile{
		Windows: []windows.ParkedWindow{{ID: 12, BundleID: "com.brave.Browser", Title: "Go packages"}},
		Hidden:  []windows.HiddenApp{{PID: 40, BundleID: "md.obsidian"}},
	}
	tests := []struct {
		name    string
		file    *windows.ParkedFile // Nil means no file.
		putErr  error
		wantPut bool
		wantErr bool
	}{
		{name: "no file"},
		{name: "empty file", file: &windows.ParkedFile{}},
		{name: "parked windows", file: &parked, wantPut: true},
		{name: "failure", file: &parked, putErr: errors.New("window not found"), wantPut: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, config.ParkedFile)
			if tt.file != nil {
				if err := os.WriteFile(path, mustJSON(t, *tt.file), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var put []string
			err := waitAndRestore(strings.NewReader("anything"), dir, func(p string) (windows.Restored, error) {
				put = append(put, p)
				return windows.Restored{}, tt.putErr
			}, func() {})
			if (len(put) > 0) != tt.wantPut || (tt.wantPut && put[0] != path) {
				t.Errorf("put back %q, want it called (%v) with %s", put, tt.wantPut, path)
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, want an error: %v", err, tt.wantErr)
			}
		})
	}
}

// TestWatchdogStopsVSCode checks that the watchdog deals with the VS Code
// for the Web server's record, which a Bench that crashed leaves (the
// vscode package's tests check that stopping from a record works).
func TestWatchdogStopsVSCode(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, config.VSCodeFile)
	if err := os.WriteFile(record, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := waitAndRestore(strings.NewReader(""), dir, putNothing, func() {})
	if err == nil {
		t.Error("waitAndRestore() = nil with a damaged vscode.json, want an error")
	}
	if _, err := os.Stat(record); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("vscode.json is still there after the watchdog: %v", err)
	}
}

// TestVSCodeOptions checks that the app keeps the VS Code for the Web
// server's token in the support folder, not in the temporary folder, which
// macOS clears of files that haven't been used for a few days.
func TestVSCodeOptions(t *testing.T) {
	dir := t.TempDir()
	opts := vscodeOptions(dir)
	if opts.TokenDir != dir {
		t.Errorf("TokenDir = %q, want the support folder, %q", opts.TokenDir, dir)
	}
	if want := filepath.Join(dir, config.VSCodeFile); opts.Record != want {
		t.Errorf("Record = %q, want %q", opts.Record, want)
	}
}

func TestWhileLooping(t *testing.T) {
	var looping atomic.Bool
	worked := false
	whileLooping(func(stop <-chan struct{}) {
		looping.Store(true)
		<-stop
		looping.Store(false)
	}, func() {
		deadline := time.Now().Add(5 * time.Second)
		for !looping.Load() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		worked = looping.Load()
	})
	if !worked {
		t.Error("the work didn't run while the loop was running")
	}

	// A loop that can't run (off the main thread) returns at once; the
	// work still finishes first.
	finished := false
	whileLooping(func(<-chan struct{}) {}, func() {
		time.Sleep(20 * time.Millisecond)
		finished = true
	})
	if !finished {
		t.Error("whileLooping returned before the work finished")
	}
}

// TestRestoredSummary checks that bench restore reports what it put back,
// and not, as the file listed them, windows that had closed and apps that
// had quit.
func TestRestoredSummary(t *testing.T) {
	tests := []struct {
		r    windows.Restored
		want string
	}{
		{windows.Restored{}, ""},
		{windows.Restored{Windows: 1}, "Put back 1 window."},
		{windows.Restored{Windows: 3, Apps: 1}, "Put back 3 windows and 1 app."},
		{windows.Restored{Apps: 2}, "Put back 2 apps."},
		{windows.Restored{Windows: 1, Closed: 2}, "Put back 1 window; 2 windows had closed."},
		{windows.Restored{Closed: 1, Quit: 2}, "Put back nothing; 1 window had closed and 2 apps had quit."},
		{windows.Restored{Windows: 2, Apps: 1, Quit: 1}, "Put back 2 windows and 1 app; 1 app had quit."},
	}
	for _, tt := range tests {
		if got := restoredSummary(tt.r); got != tt.want {
			t.Errorf("restoredSummary(%+v) = %q, want %q", tt.r, got, tt.want)
		}
	}
}

// putNothing is a putFunc that puts nothing back.
func putNothing(string) (windows.Restored, error) { return windows.Restored{}, nil }

// writeParked writes a parked.json listing one window in dir.
func writeParked(t *testing.T, dir string) {
	t.Helper()
	f := windows.ParkedFile{Windows: []windows.ParkedWindow{{ID: 12, BundleID: "com.brave.Browser", Title: "Go packages"}}}
	if err := windows.WriteParked(filepath.Join(dir, config.ParkedFile), f); err != nil {
		t.Fatal(err)
	}
}

// TestFinishArrange checks that bench arrange removes its temporary support
// folder only when nothing is left to put back, and otherwise keeps it,
// with parked.json, and says how to put the windows back.
func TestFinishArrange(t *testing.T) {
	tests := []struct {
		name         string
		temporary    bool
		parked       bool // parked.json lists a window.
		watchdogDone bool
		wantKept     bool
		wantHint     bool
	}{
		{name: "all back", temporary: true, watchdogDone: true},
		{name: "a window left parked", temporary: true, parked: true, watchdogDone: true, wantKept: true, wantHint: true},
		{name: "the watchdog still running", temporary: true, wantKept: true, wantHint: true},
		{name: "the config's own folder", watchdogDone: true, wantKept: true},
		{name: "the config's own folder, with a window left", parked: true, watchdogDone: true, wantKept: true, wantHint: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "bench arrange")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.parked {
				writeParked(t, dir)
			}
			var stderr bytes.Buffer
			if err := finishArrange(&stderr, arrangeSetup{Dir: dir, Temporary: tt.temporary}, tt.watchdogDone); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(dir)
			if kept := err == nil; kept != tt.wantKept {
				t.Errorf("kept the folder: %v, want %v", kept, tt.wantKept)
			}
			hint := "bench restore --dir '" + dir + "'"
			if got := strings.Contains(stderr.String(), hint); got != tt.wantHint {
				t.Errorf("stderr = %q; want the hint %q: %v", stderr.String(), hint, tt.wantHint)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/var/folders/x1/T/bench-arrange-123", "/var/folders/x1/T/bench-arrange-123"},
		{"/Users/me/Library/Application Support/Bench", "'/Users/me/Library/Application Support/Bench'"},
		{"/tmp/it's", `'/tmp/it'\''s'`},
		{"", "''"},
	}
	for _, tt := range tests {
		if got := shellQuote(tt.in); got != tt.want {
			t.Errorf("shellQuote(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestPreviewDir(t *testing.T) {
	t.Setenv("BENCH_HOME", "")
	base, err := config.Dir()
	if err != nil {
		t.Skip(err)
	}
	if got, _ := previewDir(""); got != filepath.Join(base, previewFolder) {
		t.Errorf("previewDir() = %q, want the Preview folder in %s", got, base)
	}
	// The preview never uses the app's own folder, where its engine would
	// drop the app's parked-window records.
	home := t.TempDir()
	t.Setenv("BENCH_HOME", home)
	if got, err := previewDir(""); got != filepath.Join(home, previewFolder) {
		t.Errorf("previewDir() with BENCH_HOME = %q, %v; want the Preview folder in it", got, err)
	}
	if got, _ := previewDir("/elsewhere"); got != "/elsewhere" {
		t.Errorf("previewDir(/elsewhere) = %q", got)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func lines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
