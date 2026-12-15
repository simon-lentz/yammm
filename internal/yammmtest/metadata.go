package yammmtest

import "maps"

// ReplaceMetadata returns an edit for snapshot.UpdateMetadata that replaces the whole metadata with want.
func ReplaceMetadata(want map[string]string) func(meta map[string]string) error {
	return func(meta map[string]string) error {
		clear(meta)
		maps.Copy(meta, want)
		return nil
	}
}
