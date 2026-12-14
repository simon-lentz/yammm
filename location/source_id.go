package location

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// SourceID identifies a source within a build: a file, or a synthetic source such as "<stdin>" or
// "test://unit/person.yammm". It is comparable, so it can key a map. File-backed identities compare up to
// NFC, and synthetic ones as written. The zero value is invalid.
type SourceID struct {
	cp        canonicalPath
	synthetic string
}

// NewSourceID returns the identity of a synthetic source named name, such as "test://unit/person.yammm". It
// refuses, in this order, an empty name ([ErrEmptySourceID]), one that starts with a slash, two backslashes,
// or an ASCII letter, a colon and a separator ([ErrAbsolutePathSourceID]), one that is not valid UTF-8
// ([ErrInvalidUTF8Path]), and one that holds a character [strconv.IsPrint] refuses
// ([ErrUnprintableSourceID]).
func NewSourceID(name string) (SourceID, error) {
	if err := validateSynthetic(name); err != nil {
		return SourceID{}, err
	}
	return SourceID{synthetic: name}, nil
}

func validateSynthetic(name string) error {
	if name == "" {
		return ErrEmptySourceID
	}
	if looksLikeAbsolute(name) {
		return fmt.Errorf("%w: %q; it starts as a file-backed source's path does: with a slash, two backslashes, or a drive letter, a colon and a separator", ErrAbsolutePathSourceID, name)
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidUTF8Path, name)
	}
	for _, r := range name {
		if !strconv.IsPrint(r) {
			return fmt.Errorf("%w: %q holds %U", ErrUnprintableSourceID, name, r)
		}
	}
	return nil
}

// SourceIDFromPath returns the file-backed identity of path, resolved by the package doc's rules. A path that
// does not exist yet is allowed. A path that does not resolve returns the resolver's error, which names a
// non-empty path once.
func SourceIDFromPath(path string) (SourceID, error) {
	host, err := hostpath.Resolve(path)
	if err != nil {
		return SourceID{}, err //nolint:wrapcheck // the resolver's error names path
	}
	return SourceID{cp: identityOf(host)}, nil
}

// ResolveSourcePath returns the identity of p and the host path it was derived from, out of one resolution.
// It fails where [SourceIDFromPath] does.
func ResolveSourcePath(p string) (SourceID, string, error) {
	host, err := hostpath.Resolve(p)
	if err != nil {
		return SourceID{}, "", err //nolint:wrapcheck // the error names p
	}
	return SourceID{cp: identityOf(host)}, host, nil
}

// String returns the identity of a file-backed source, or a synthetic source's name.
func (s SourceID) String() string {
	if s.synthetic != "" {
		return s.synthetic
	}
	return s.cp.String()
}

// Rel returns s written relative to the directory base, climbing with ".." segments where s is not under
// base, and true. It compares the two identities segment by segment, never through the host. It returns false
// for a synthetic or zero source or base, for s equal to base or one of its ancestors, and for a source on
// another volume.
func (s SourceID) Rel(base SourceID) (string, bool) {
	if s.cp.IsZero() || base.cp.IsZero() {
		return "", false
	}
	sv, to := splitVolume(s.cp.path)
	dv, from := splitVolume(base.cp.path)
	if sv != dv {
		return "", false
	}
	to, from = strings.Trim(to, "/"), strings.Trim(from, "/")
	for from != "" && to != "" {
		f, fromRest, _ := strings.Cut(from, "/")
		t, toRest, _ := strings.Cut(to, "/")
		if f != t {
			break
		}
		from, to = fromRest, toRest
	}
	if to == "" {
		return "", false
	}
	if from == "" {
		return to, true
	}
	climb := strings.Count(from, "/") + 1
	var b strings.Builder
	b.Grow(3*climb + len(to))
	for range climb {
		b.WriteString("../")
	}
	b.WriteString(to)
	return b.String(), true
}

// splitVolume splits an identity into its volume, a network share "//server/share", a drive "C:" or "", and
// the rest.
func splitVolume(p string) (volume, rest string) {
	if strings.HasPrefix(p, "//") {
		i := strings.IndexByte(p[2:], '/')
		if i < 0 {
			return p, ""
		}
		j := strings.IndexByte(p[2+i+1:], '/')
		if j < 0 {
			return p, ""
		}
		return p[:2+i+1+j], p[2+i+1+j:]
	}
	if len(p) >= 2 && isLetter(p[0]) && p[1] == ':' {
		return p[:2], p[2:]
	}
	return "", p
}

// IsZero reports whether s is the zero value, which identifies nothing.
func (s SourceID) IsZero() bool {
	return s.cp.IsZero() && s.synthetic == ""
}

// IsFilePath reports whether s is file-backed.
func (s SourceID) IsFilePath() bool {
	return !s.cp.IsZero()
}
