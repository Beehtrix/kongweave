package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIOutputsAndFailure(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "deck", "overlays", "prod")
	out := filepath.Join(t.TempDir(), "out")
	var stdout, stderr bytes.Buffer
	if err := run([]string{"build", dir, "-o", out}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "Built deck bundle") {
		t.Fatal("build mixes logs and artifacts")
	}
	original, err := os.ReadFile(filepath.Join(out, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"build", dir, "-o", out}, &stdout, &stderr); err == nil {
		t.Fatal("overwrote existing bundle")
	}
	after, _ := os.ReadFile(filepath.Join(out, "config.yaml"))
	if !bytes.Equal(original, after) {
		t.Fatal("changed existing bundle")
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"explain", dir, "--kind", "plugins", "--name", "rate-limiting", "--scope", "route=catalog-public", "--field", "/config/minute", "--json"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"operation": "merge"`) || stderr.Len() != 0 || strings.Contains(stdout.String(), "600") {
		t.Fatal("incorrect explain output")
	}
}

func TestCLIHelpAndUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"build", "--help"}, {"explain", "--help"}, {"build", "dir", "--help"}, {"explain", "dir", "--kind", "plugins", "-h"}} {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "Usage:") || stderr.Len() != 0 {
			t.Fatalf("%v: %v (stdout %d bytes, stderr %d bytes)", args, err, stdout.Len(), stderr.Len())
		}
	}
	var out bytes.Buffer
	if err := run([]string{"version"}, &out, &out); err != nil || out.Len() == 0 {
		t.Fatal(err)
	}
	// A flag value that looks like a help option is a value, not a help request.
	dir := filepath.Join("..", "..", "examples", "deck", "overlays", "prod")
	out.Reset()
	err := run([]string{"explain", dir, "--kind", "services", "--name", "--help"}, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "expected 1, actual 0") || strings.Contains(out.String(), "Usage:") {
		t.Fatalf("value --help treated as help: %v / %q", err, out.String())
	}
	absDir, _ := filepath.Abs(dir)
	cwd, _ := os.Getwd()
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(cwd)
	out.Reset()
	if err := run([]string{"build", absDir, "--output", "-h"}, &out, &out); err != nil || strings.Contains(out.String(), "Usage:") {
		t.Fatalf("value -h treated as help: %v / %q", err, out.String())
	}
	if _, err := os.Stat(filepath.Join("-h", "config.yaml")); err != nil {
		t.Fatal("bundle was not written to the directory named -h")
	}
	for _, args := range [][]string{{"wat"}, {"build"}, {"build", "--output", "x"}, {"build", "x", "extra"}} {
		var out bytes.Buffer
		if err := run(args, &out, &out); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestCLIFlagPlacementAndErrors(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "deck", "overlays", "prod")
	explain := []string{"--kind", "plugins", "--name", "rate-limiting", "--scope", "route=catalog-public", "--json"}
	for name, args := range map[string][]string{
		"flags after":  append([]string{"explain", dir}, explain...),
		"flags before": append(append([]string{"explain"}, explain...), dir),
		"both sides":   append(append([]string{"explain"}, explain[:4]...), append([]string{dir}, explain[4:]...)...),
	} {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err != nil || !strings.HasPrefix(stdout.String(), "[") {
			t.Fatalf("%s: %v / %q", name, err, stdout.String())
		}
	}
	out := filepath.Join(t.TempDir(), "bundle")
	var stdout, stderr bytes.Buffer
	if err := run([]string{"build", "-o", out, dir}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "config.yaml")); err != nil {
		t.Fatal("flags before the directory did not write the bundle")
	}
	// "--" ends flag parsing: the directory after it is positional.
	out2 := filepath.Join(t.TempDir(), "bundle2")
	stdout.Reset()
	if err := run([]string{"build", "-o", out2, "--", dir}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out2, "config.yaml")); err != nil {
		t.Fatal("-- before the directory did not write the bundle")
	}
	// A flag value that looks like a flag, followed by a real terminator.
	absDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWd) })
	stdout.Reset()
	if err := run([]string{"build", "-o", "-o", "--", absDir}, &stdout, &stderr); err != nil {
		t.Fatalf("-o -o -- DIR: %v", err)
	}
	if _, err := os.Stat(filepath.Join("-o", "config.yaml")); err != nil {
		t.Fatal("-o -o -- DIR did not write bundle to -o")
	}
	err = run([]string{"explain", "--name", "-o", "--", absDir}, &stdout, &stderr)
	if err != nil && (strings.Contains(err.Error(), "provide one overlay") || strings.Contains(err.Error(), "unexpected positional")) {
		t.Fatalf("--name -o -- DIR: %v", err)
	}
	// Everything after the real terminator is positional, so -h is not help.
	err = run([]string{"build", "-o", "-o", "--", absDir, "-h"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "unexpected positional") {
		t.Fatalf("-o -o -- DIR -h: got %v", err)
	}
	err = run([]string{"explain", "--name", "-o", "--", absDir, "-h"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "unexpected positional") {
		t.Fatalf("--name -o -- DIR -h: got %v", err)
	}
	if err := os.Chdir(oldWd); err != nil {
		t.Fatal(err)
	}
	// A "--" that is itself a flag value is not a terminator.
	err = run([]string{"explain", "--name", "--", absDir}, &stdout, &stderr)
	if err != nil && (strings.Contains(err.Error(), "provide one overlay") || strings.Contains(err.Error(), "unexpected positional")) {
		t.Fatalf("--name -- DIR: got %v", err)
	}
	for _, args := range [][]string{{"build", "--help", dir}, {"build", dir, "-h"}, {"explain", "--kind", "plugins", "-h", dir}} {
		stdout.Reset()
		if err := run(args, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "Usage:") {
			t.Fatalf("%v: help not printed: %v", args, err)
		}
	}
	// A flag value that looks like help stays a value when the directory comes last.
	stdout.Reset()
	err = run([]string{"explain", "--kind", "services", "--name", "--help", dir}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "expected 1, actual 0") || strings.Contains(stdout.String(), "Usage:") {
		t.Fatalf("value --help treated as help: %v / %q", err, stdout.String())
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"build", "-o", "x"}, "provide one overlay directory"},
		{[]string{"build", dir, "other"}, "unexpected positional arguments"},
		{[]string{"build", "--", dir, "-o", "x"}, "unexpected positional arguments"},
		{[]string{"build", "--", dir, "-h"}, "unexpected positional arguments"},
		{[]string{"build", dir, "--", "-o", "x"}, "unexpected positional arguments"},
		{[]string{"build", "--", "-o"}, "cannot open overlay"},
		{[]string{"build", dir, "--outptu", "x"}, "flag provided but not defined: -outptu; run kongweave --help"},
		{[]string{"build", "--outptu", "x", dir}, "flag provided but not defined: -outptu; run kongweave --help"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(c.args, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
			t.Fatalf("%v: got %v, want %q", c.args, err, c.want)
		}
		if stdout.Len() != 0 || stderr.Len() != 0 {
			t.Fatalf("%v: unexpected output stdout=%q stderr=%q", c.args, stdout.String(), stderr.String())
		}
	}
}
