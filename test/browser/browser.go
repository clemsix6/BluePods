// Package browser runs the web library in real browsers. The browsers are those installed
// on the machine: none is downloaded, and one that is missing fails the test.

package browser

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// stopDelay bounds how long a browser has to leave once asked to.
	stopDelay = 20 * time.Second

	// outputDelay bounds how long the helpers of a browser that has left may hold its output.
	// It is shorter than stopDelay: a slow helper costs time and fails nothing.
	outputDelay = 5 * time.Second
)

// crashFolder is where Chrome keeps its crash reports, inside the profile of the test.
const crashFolder = "crashes"

// installations lists, for each browser, where to look for it: the macOS application
// first, then the command on the PATH. A wrapper script on the PATH of macOS would not pass
// the signal that stops the browser on.
var installations = map[string][]string{
	"chrome":  {"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome"},
	"firefox": {"/Applications/Firefox.app/Contents/MacOS/firefox", "firefox"},
}

// firefoxPreferences keep a new profile quiet: no first run page, no report, no update.
const firefoxPreferences = `user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("datareporting.policy.dataSubmissionEnabled", false);
user_pref("toolkit.telemetry.enabled", false);
user_pref("app.update.enabled", false);
`

// Names returns the browsers to test, from the BROWSERS variable, Chrome and Firefox by default.
func Names() []string {
	list := strings.FieldsFunc(os.Getenv("BROWSERS"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(list) == 0 {
		return []string{"chrome", "firefox"}
	}

	return list
}

// Open shows url in a browser without a window, with a profile of its own, and closes it
// when the test ends.
func Open(t *testing.T, name, url string) {
	t.Helper()

	binary, err := find(name)
	if err != nil {
		t.Fatal(err)
	}

	// Asked for before the browser starts, so that it is removed after the browser left.
	profile := t.TempDir()

	args, err := arguments(name, profile, url)
	if err != nil {
		t.Fatalf("prepare the profile: %v", err)
	}

	output := &bytes.Buffer{}
	command := exec.Command(binary, args...)
	command.Env = environment(profile)
	command.Stdout, command.Stderr = output, output
	command.WaitDelay = outputDelay

	if err := command.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}

	t.Cleanup(func() {
		stop(t, command)

		if _, err := os.Stat(filepath.Join(profile, crashFolder)); name == "chrome" && err != nil {
			t.Errorf("Chrome did not keep its crash reports in the folder of the test: %v", err)
		}

		if t.Failed() {
			t.Logf("output of %s:\n%s", name, output)
		}
	})
}

// find returns the program of a browser.
func find(name string) (string, error) {
	candidates, known := installations[name]
	if !known {
		return "", fmt.Errorf("unknown browser %q", name)
	}

	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}

	return "", fmt.Errorf("%s is not installed: looked for %s", name, strings.Join(candidates, ", "))
}

// arguments prepares the profile of a browser and returns the command line that shows url.
func arguments(name, profile, url string) ([]string, error) {
	if name == "firefox" {
		path := filepath.Join(profile, "user.js")
		if err := os.WriteFile(path, []byte(firefoxPreferences), 0o600); err != nil {
			return nil, fmt.Errorf("write the preferences:\n%w", err)
		}

		return []string{"--headless", "--no-remote", "--profile", profile, url}, nil
	}

	return []string{
		"--headless=new", "--no-first-run", "--no-default-browser-check",
		// Neither the keychain of the person nor their password manager is touched.
		"--use-mock-keychain", "--password-store=basic",
		// The built-in extensions have processes of their own, which outlive the browser.
		"--disable-extensions", "--disable-component-extensions-with-background-pages",
		"--user-data-dir=" + profile, url,
	}, nil
}

// environment is that of the test, without what a test runner injects into the processes it
// starts: a browser may refuse to run with a library it did not load itself. It also keeps
// the crash reporters away from the person's own folders, which Chrome uses for that
// whatever the profile.
func environment(profile string) []string {
	kept := []string{"BREAKPAD_DUMP_LOCATION=" + filepath.Join(profile, crashFolder), "MOZ_CRASHREPORTER_DISABLE=1"}

	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "DYLD_INSERT_LIBRARIES=") {
			kept = append(kept, variable)
		}
	}

	return kept
}

// stop ends a browser by its own process and waits for it, and for the processes that hold
// its output. Firefox ignores an interrupt.
func stop(t *testing.T, command *exec.Cmd) {
	t.Helper()

	if err := command.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Logf("stop the browser: %v", err)
	}

	left := make(chan struct{})

	go func() {
		// The browser was asked to leave: how it did says nothing about the test.
		_ = command.Wait()
		close(left)
	}()

	select {
	case <-left:
	case <-time.After(stopDelay):
		t.Errorf("the browser did not leave within %v", stopDelay)

		if err := command.Process.Kill(); err != nil {
			t.Logf("kill the browser: %v", err)
		}

		<-left
	}
}
