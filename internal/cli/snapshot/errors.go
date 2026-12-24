package snapshot

import "github.com/simon-lentz/yammm/diagnostic"

// W_SNAPSHOT_PATH_EXTENSION warns that a snapshot was written where a scan for .ys files does not find it.
var W_SNAPSHOT_PATH_EXTENSION = diagnostic.NewCode("W_SNAPSHOT_PATH_EXTENSION")
