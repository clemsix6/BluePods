package browser

import (
	"maps"
	"slices"
	"testing"
	"time"
)

// pageTimeout bounds how long a page has to say it is done.
const pageTimeout = 60 * time.Second

func TestLibrary_Sample(t *testing.T) {
	runPage(t, "sample", "accepts what the browser signed", "refuses a replaced signature", "the page stays responsive")
}

func TestLibrary_Keys(t *testing.T) {
	runPage(t, "keys",
		"create gives a secret and a public key",
		"a taken name is refused",
		"the stored key cannot be exported",
		"open after a reload gives a key that signs",
		"import of the secret signs as Go does",
		"a bad secret is refused and stores nothing",
		"create fails before the secret when storage fails",
	)
}

func TestLibrary_Crash(t *testing.T) {
	runPage(t, "crash",
		"the program answers",
		"an unknown method is refused",
		"a pending call is rejected",
		"the call that crashes is rejected",
		"a later call is rejected",
		"nothing escapes to the page",
	)
}

// runPage shows a page in each browser, and expects it to pass the checks it names.
func runPage(t *testing.T, page string, checks ...string) {
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			base, reports := Serve(t)
			Open(t, name, base+"/"+page+".html?b="+name)
			collect(t, reports, checks)
		})
	}
}

// collect reads what a page reports until it is done, and fails for each error, each
// missing check, and a page that never ends.
func collect(t *testing.T, reports <-chan Report, checks []string) {
	t.Helper()

	passed := map[string]bool{}
	deadline := time.After(pageTimeout)

	for {
		select {
		case report := <-reports:
			if report.Check == "done" {
				expect(t, passed, checks)
				return
			}

			if report.Error != "" {
				t.Errorf("%s: %s: %s", report.Browser, report.Check, report.Error)
			} else {
				passed[report.Check] = true
			}

			if report.Note != "" {
				t.Logf("%s: %s: %s", report.Browser, report.Check, report.Note)
			}
		case <-deadline:
			t.Fatalf("the page is not done after %v, checks passed: %q", pageTimeout, slices.Sorted(maps.Keys(passed)))
		}
	}
}

// expect fails for each check that did not pass.
func expect(t *testing.T, passed map[string]bool, checks []string) {
	t.Helper()

	for _, check := range checks {
		if !passed[check] {
			t.Errorf("check %q did not pass", check)
		}
	}
}
