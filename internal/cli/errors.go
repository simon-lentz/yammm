package cli

import "github.com/simon-lentz/yammm/diagnostic"

// E_COMMAND_FAILED states, in a --json document, a failure or an exit code that the document's other issues do
// not account for.
var E_COMMAND_FAILED = diagnostic.NewCode("E_COMMAND_FAILED")

// DetailKeyExitCode is the process exit code an [E_COMMAND_FAILED] issue carries.
const DetailKeyExitCode = "exit_code"
