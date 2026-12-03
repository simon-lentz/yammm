// Package clicode holds the diagnostic codes and the detail key that only the
// yammm command emits. No library call returns them, so they are not part of
// diag's public set. Each is registered with [diag.NewCode] when the package is
// initialised, under the E_ or W_ string the command's output carries, so its
// string is unique among every code the module registers. docs/SPEC.md states
// what each code reports.
//
// The package sits under the module's internal directory, not the command's,
// so that diag's registry tests can import it and judge its codes with every
// other.
package clicode

import "github.com/simon-lentz/yammm/diag"

var (
	// CommandFailed carries a command-line failure that is not a diagnostic into
	// a --json document, with the process exit code as its exit_code detail.
	CommandFailed = diag.NewCode("E_COMMAND_FAILED")

	// InvalidTypeTag reports a JSON document's top-level key that is no type name.
	InvalidTypeTag = diag.NewCode("E_INVALID_TYPE_TAG")

	// DataParse reports an instance document that is not well formed.
	DataParse = diag.NewCode("E_DATA_PARSE")

	// SnapshotPathExtension warns that a snapshot was written where a scan for
	// .ys files does not find it.
	SnapshotPathExtension = diag.NewCode("W_SNAPSHOT_PATH_EXTENSION")
)

// DetailKeyExitCode is the process exit code a command failure carries. Used
// with [CommandFailed].
const DetailKeyExitCode = "exit_code"
