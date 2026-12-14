//go:build !linux

package hostpath

// No other host yammm ships a binary for keeps a procfs descriptor table.
func procDescriptorTable(string) bool { return false }

// procfsEntries is false: off Linux /dev/fd is no procfs table.
const procfsEntries = false

// ownDescriptorTable reports whether dir is the process's own descriptor
// table, the one /dev/fd reaches.
func ownDescriptorTable(dir string) bool { return sameFile(dir, "/dev/fd") }
