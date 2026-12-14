package scripttest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// probeToolchain writes a script that sources scripts/toolchain.sh and reports its environment. A caller that
// only runs the file gets no exported variable.
func probeToolchain(f *fixture) result {
	f.write("scripts/probe.sh", "#!/usr/bin/env bash\nset -euo pipefail\n. scripts/toolchain.sh\necho \"pinned=${GOTOOLCHAIN:-<unset>}\"\n")
	return f.run("probe.sh")
}

// A host one release ahead of go.mod runs a different standard library and can pass a gate CI then fails.
func TestToolchainScript_RefusesAToolchainThatIsNotTheModulesOwn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("go.mod", "module "+fixtureModule+"\n\ngo 1.0.0\n")

	r := probeToolchain(f)

	r.wantCode(t, 2)
	r.wantStderr(t, "go.mod pins go1.0.0")
}

func TestToolchainScript_RefusesAGoModWithNoDirective(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("go.mod", "module "+fixtureModule+"\n")

	r := probeToolchain(f)

	r.wantCode(t, 2)
	r.wantStderr(t, "names no go directive")
}

// CI sets GOTOOLCHAIN=local to forbid a download, and the check then verifies local's claim.
func TestToolchainScript_LeavesACallersOwnChoiceAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	r := probeToolchain(f)

	r.wantCode(t, 0)
	r.wantStdout(t, "pinned=local")
}

func TestToolchainScript_PinsWhenTheCallerChoseNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("scripts/probe.sh", "#!/usr/bin/env bash\nset -euo pipefail\nunset GOTOOLCHAIN\n. scripts/toolchain.sh\necho \"pinned=${GOTOOLCHAIN:-<unset>}\"\n")

	r := f.run("probe.sh")

	r.wantCode(t, 0)
	if want := "pinned=go" + goDirective(); !strings.Contains(r.stdout, want) {
		t.Errorf("stdout does not hold %q\nstdout:\n%s\nstderr:\n%s", want, r.stdout, r.stderr)
	}
}

func TestToolchainScript_RefusesADirectoryWithNoModuleFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.dir, "go.mod")); err != nil {
		t.Fatal(err)
	}

	r := probeToolchain(f)

	r.wantCode(t, 2)
	r.wantStderr(t, "toolchain: no go.mod in ")
}

// A caller working on another checkout changes into it, so an exported TOOLCHAIN_ROOT changes nothing.
func TestToolchainScript_ReadsTheWorkingDirectorysModuleAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("elsewhere/go.mod", "module other\n\ngo 1.0.0\n")
	f.env = []string{"TOOLCHAIN_ROOT=elsewhere"}

	r := probeToolchain(f)

	r.wantCode(t, 0)
	r.wantStdout(t, "pinned=local")
}

// git's autocrlf writes a checkout with CRLF line endings on Windows.
func TestToolchainScript_ReadsAModuleFileWithCRLFLineEndings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("go.mod", "module "+fixtureModule+"\r\n\r\ngo "+goDirective()+"\r\n")
	f.write("scripts/probe.sh", "#!/usr/bin/env bash\nset -euo pipefail\nunset GOTOOLCHAIN\n. scripts/toolchain.sh\necho \"pinned=${GOTOOLCHAIN:-<unset>}\"\n")

	r := f.run("probe.sh")

	r.wantCode(t, 0)
	if want := "pinned=go" + goDirective() + "\n"; !strings.Contains(r.stdout, want) {
		t.Errorf("stdout does not hold %q\nstdout:\n%s\nstderr:\n%s", want, r.stdout, r.stderr)
	}
}

func TestGateScripts_RefuseAToolchainThatIsNotTheModulesOwn(t *testing.T) {
	t.Parallel()
	for _, script := range []string{"test.sh", "committest.sh", "vet.sh", "lint.sh", "lintconfig.sh", "gomodtidy.sh"} {
		t.Run(script, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.copyScript(script)
			f.write("go.mod", "module "+fixtureModule+"\n\ngo 1.0.0\n")
			f.index()

			r := f.run(script)

			r.wantCode(t, 2)
			r.wantStderr(t, "go.mod pins go1.0.0")
		})
	}
}

func TestDirectiveOf(t *testing.T) {
	t.Parallel()
	for version, want := range map[string]string{
		"go1.26.0":          "1.26.0",
		"go1.27rc1":         "1.27rc1",
		"go1.26.0 X:jsonv2": "1.26.0",
	} {
		if got := directiveOf(version); got != want {
			t.Errorf("directiveOf(%q) = %q, want %q", version, got, want)
		}
	}
}

// With CDPATH set, bash's cd prints the directory it chose, which reads as a diff.
func TestGomodtidyScript_IgnoresAnExportedCDPATH(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.copyScript("gomodtidy.sh")
	f.write("sub/go.mod", "module sub\n\ngo "+goDirective()+"\n")
	f.write("sub/sub.go", "package sub\n")
	f.index()
	f.env = []string{"CDPATH=.:" + t.TempDir()}

	r := f.run("gomodtidy.sh")

	r.wantCode(t, 0)
}
