// Package clicode holds the diagnostic codes and the detail key that only the yammm command emits, registered
// with [diag.NewCode]. docs/SPEC.md states what each code reports.
//
// The package sits under the module's internal directory, not the command's, so that diag's registry tests
// can import it.
package clicode

import "github.com/simon-lentz/yammm/diag"

var (
	// CommandFailed states, in a --json document, a failure or an exit code that the document's other issues do
	// not account for.
	CommandFailed = diag.NewCode("E_COMMAND_FAILED")

	// InvalidTypeTag reports a JSON document's top-level key that is no type name.
	InvalidTypeTag = diag.NewCode("E_INVALID_TYPE_TAG")

	// DataParse reports an instance document that the command cannot parse.
	DataParse = diag.NewCode("E_DATA_PARSE")

	// SnapshotPathExtension warns that a snapshot was written where a scan for
	// .ys files does not find it.
	SnapshotPathExtension = diag.NewCode("W_SNAPSHOT_PATH_EXTENSION")
)

// DetailKeyExitCode is the process exit code a [CommandFailed] issue carries.
const DetailKeyExitCode = "exit_code"
