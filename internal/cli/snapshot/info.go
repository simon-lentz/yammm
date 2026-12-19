package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func newInfoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "info [<snapshot.ys>]",
		Short: "Print summary information about a snapshot file or directory of snapshots",
		Long: "Read metadata and statistics from a .ys file without loading the schema. " +
			"Pass --header-only to read only the header and the types table, skipping the instance body and " +
			"integrity check — useful for dispatch-style workloads scanning many files. " +
			"Pass --dir <path> to iterate the .ys files of a directory that the scan admits (header-only; " +
			"mutually exclusive with the positional file argument).",
		Args: cobra.MaximumNArgs(1),
		RunE: cli.WithDiagnostics(runInfo),
	}
	cmd.Flags().Bool("header-only", false,
		"read header only (skip instance body and integrity check; cost is the header and the types table, typically < 1 KiB per file)")
	cmd.Flags().String("dir", "",
		"scan the .ys files of the given directory that the scan admits (header-only; mutually exclusive with the positional file argument)")
	return cmd
}

func runInfo(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	if cmd.Flags().Changed("dir") {
		dirPath, _ := cmd.Flags().GetString("dir")
		if len(args) > 0 {
			return cli.Usagef("--dir is mutually exclusive with a positional file argument")
		}
		if err := cli.CheckOperand("snapshot directory", dirPath); err != nil {
			return err
		}
		return runInfoDir(cmd, sink, dirPath)
	}
	if len(args) == 0 {
		return cli.Usagef("either --dir or a positional .ys file is required")
	}
	if err := cli.CheckOperand("snapshot file", args[0]); err != nil {
		return err
	}
	// A diagnostic names the file relative to where info was run.
	if wd, err := os.Getwd(); err == nil {
		sink.SetSource(nil, wd)
	}

	headerOnly, _ := cmd.Flags().GetBool("header-only")
	in, err := cli.ReadOperand(cmd.Context(), args[0], func(r io.Reader, size int64) (infoInput, error) {
		if headerOnly {
			header, err := snapshot.ReadHeader(cmd.Context(), r)
			return infoInput{size: size, header: header, headerErr: err}, nil
		}
		data, err := io.ReadAll(r)
		return infoInput{size: size, data: data}, err
	})
	if err != nil {
		what := "read file"
		if pe, ok := errors.AsType[*fs.PathError](err); ok && pe.Op == "open" {
			what = "open file"
		}
		return sink.AddSnapshotRead(args[0], fmt.Errorf("%s: %w", what, err))
	}

	if headerOnly {
		if in.headerErr != nil {
			return sink.AddSnapshotRead(args[0], in.headerErr)
		}
		sink.Add(cli.PlaceIn(args[0], headerResult(in.header, nil)))

		sink.Flush()
		w := cmd.OutOrStdout()
		dto := newHeaderDTO(in.header, in.size)
		if sink.Format() == cli.FormatJSON {
			enc, err := json.MarshalIndent(dto, "", "  ")
			if err != nil {
				return cli.Runtimef("encode JSON: %v", err)
			}
			fmt.Fprintln(w, string(enc))
			return nil
		}
		printHeader(w, dto)
		return nil
	}

	// A document that decodes and fails a structural check has a summary beside its errors.
	info, statErr := snapshot.Stat(cmd.Context(), in.data)
	exit := sink.AddSnapshotRead(args[0], statErr)
	if info == nil {
		return exit
	}

	sink.Flush()
	w := cmd.OutOrStdout()
	dto := newInfoDTO(info, in.size)

	if sink.Format() == cli.FormatJSON {
		enc, err := json.MarshalIndent(dto, "", "  ")
		if err != nil {
			return cli.Runtimef("encode JSON: %v", err)
		}
		fmt.Fprintln(w, string(enc))
		return exit
	}

	printInfo(w, dto)
	return exit
}

// infoInput is what info reads of a file: the header alone, or the whole document.
type infoInput struct {
	size      int64
	header    *snapshot.Header
	headerErr error
	data      []byte
}

// Every text read from the document is written through [termtext.String], so no byte of a .ys acts on the
// terminal.
func printInfo(w interface{ Write([]byte) (int, error) }, info *infoDTO) {
	fmt.Fprintf(w, "Snapshot: %s\n", termtext.String(info.SchemaName))
	fmt.Fprintf(w, "  Version:    %d\n", info.Version)

	fmt.Fprintf(w, "  Schema:     %s\n", termtext.String(info.SchemaName))
	fmt.Fprintf(w, "  Hash:       %s (algorithm v%d)\n", termtext.String(info.SchemaHash), info.SchemaHashAlgorithm)
	fmt.Fprintf(w, "  Integrity:  %s (%s)\n", info.IntegrityStatus, termtext.String(info.IntegrityHash))

	if info.CreatedAt != "" {
		fmt.Fprintf(w, "  Created:    %s\n", info.CreatedAt)
	} else {
		fmt.Fprintf(w, "  Created:    not set\n")
	}

	if len(info.Metadata) > 0 {
		fmt.Fprintf(w, "  Metadata:   %s\n", termtext.String(formatMetadata(info.Metadata)))
	} else {
		fmt.Fprintf(w, "  Metadata:   none\n")
	}

	printAttestation(w, info.Attestation)

	fmt.Fprintf(w, "\nTypes: %d\n", len(info.Types))
	for _, typeName := range info.Types {
		fmt.Fprintf(w, "  %s: %d instances\n", termtext.String(typeName.String()), info.InstanceCounts[typeName])
	}

	fmt.Fprintf(w, "\nSummary:\n")
	fmt.Fprintf(w, "  Total instances: %d\n", info.TotalInstances)
	fmt.Fprintf(w, "  Total edges:     %d\n", info.TotalEdges)
	fmt.Fprintf(w, "  Duplicates:      %d\n", info.DuplicateCount)
	fmt.Fprintf(w, "  Unresolved:      %d\n", info.UnresolvedCount)
	fmt.Fprintf(w, "  File size:       %d bytes\n", info.FileSize)
}

func printHeader(w interface{ Write([]byte) (int, error) }, header *headerDTO) {
	fmt.Fprintf(w, "Snapshot: %s\n", termtext.String(header.SchemaName))
	fmt.Fprintf(w, "  Version:    %d\n", header.Version)

	fmt.Fprintf(w, "  Schema:     %s\n", termtext.String(header.SchemaName))
	fmt.Fprintf(w, "  Hash:       %s (algorithm v%d)\n", termtext.String(header.SchemaHash), header.SchemaHashAlgorithm)
	fmt.Fprintf(w, "  Integrity:  %s (stored; not verified)\n", termtext.String(header.IntegrityHash))

	if header.CreatedAt != "" {
		fmt.Fprintf(w, "  Created:    %s\n", header.CreatedAt)
	} else {
		fmt.Fprintf(w, "  Created:    not set\n")
	}

	if len(header.Metadata) > 0 {
		fmt.Fprintf(w, "  Metadata:   %s\n", termtext.String(formatMetadata(header.Metadata)))
	} else {
		fmt.Fprintf(w, "  Metadata:   none\n")
	}

	printAttestation(w, header.Attestation)

	fmt.Fprintf(w, "\nTypes: %d\n", len(header.Types))
	for _, typeName := range header.Types {
		fmt.Fprintf(w, "  %s\n", termtext.String(typeName.String()))
	}
	fmt.Fprintf(w, "\nFile size: %d bytes\n", header.FileSize)
}

// printAttestation renders the header's validity claim, or names its absence.
func printAttestation(w interface{ Write([]byte) (int, error) }, att *attestationDTO) {
	if att == nil {
		fmt.Fprintf(w, "  Attested:   not stated\n")
		return
	}
	fmt.Fprintf(w, "  Attested:   values=%t associations=%t\n", att.Values, att.Associations)
}

// modTimeLayout renders a modification time at fixed width, so the key sorts as text in time order. RFC 3339
// Nano trims trailing zeros, which breaks that order.
const modTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// formatMetadata renders annotation pairs in key order, so two reports of one file are equal.
func formatMetadata(metadata map[string]string) string {
	pairs := make([]string, 0, len(metadata))
	for _, k := range slices.Sorted(maps.Keys(metadata)) {
		pairs = append(pairs, k+"="+metadata[k])
	}
	return strings.Join(pairs, ", ")
}

// The CLI owns the JSON shape of every `snapshot info` mode, since the library's Header and Info carry no
// json tags.
type attestationDTO struct {
	Values       bool `json:"values"`
	Associations bool `json:"associations"`
}

type headerDTO struct {
	Version             int                `json:"version"`
	SchemaName          string             `json:"schema_name"`
	SchemaHash          string             `json:"schema_hash"`
	SchemaHashAlgorithm int                `json:"schema_hash_algorithm"`
	IntegrityHash       string             `json:"integrity_hash"`
	CreatedAt           string             `json:"created_at"`
	Metadata            map[string]string  `json:"metadata"`
	Types               []snapshot.TypeRef `json:"types"`
	Attestation         *attestationDTO    `json:"attestation"`
	FileSize            int64              `json:"file_size"`
}

type infoDTO struct {
	Version             int                      `json:"version"`
	SchemaName          string                   `json:"schema_name"`
	SchemaHash          string                   `json:"schema_hash"`
	SchemaHashAlgorithm int                      `json:"schema_hash_algorithm"`
	IntegrityHash       string                   `json:"integrity_hash"`
	CreatedAt           string                   `json:"created_at"`
	Metadata            map[string]string        `json:"metadata"`
	Types               []snapshot.TypeRef       `json:"types"`
	InstanceCounts      map[snapshot.TypeRef]int `json:"instance_counts"`
	TotalInstances      int                      `json:"total_instances"`
	TotalEdges          int                      `json:"total_edges"`
	DuplicateCount      int                      `json:"duplicate_count"`
	UnresolvedCount     int                      `json:"unresolved_count"`
	Attestation         *attestationDTO          `json:"attestation"`
	FileSize            int64                    `json:"file_size"`
	IntegrityStatus     string                   `json:"integrity_status"`
}

// orEmptyMap writes absent metadata as an empty object, as types is written.
func orEmptyMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// createdAtText renders a header's created_at in RFC 3339 at the precision it holds, and the zero time, which
// stands for none, as "".
func createdAtText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

func newAttestationDTO(att *graph.Attestation) *attestationDTO {
	if att == nil {
		return nil
	}
	return &attestationDTO{Values: att.Values, Associations: att.Associations}
}

func newHeaderDTO(header *snapshot.Header, fileSize int64) *headerDTO {
	if header == nil {
		return nil
	}
	return &headerDTO{
		Version:             header.Version,
		SchemaName:          header.SchemaName,
		SchemaHash:          header.SchemaHash,
		SchemaHashAlgorithm: header.SchemaHashAlgorithm,
		IntegrityHash:       header.IntegrityHash,
		CreatedAt:           createdAtText(header.CreatedAt),
		Metadata:            orEmptyMap(header.Metadata),
		Types:               header.Types,
		Attestation:         newAttestationDTO(header.Attestation),
		FileSize:            fileSize,
	}
}

func newInfoDTO(info *snapshot.Info, fileSize int64) *infoDTO {
	if info == nil {
		return nil
	}
	return &infoDTO{
		Version:             info.Version,
		SchemaName:          info.SchemaName,
		SchemaHash:          info.SchemaHash,
		SchemaHashAlgorithm: info.SchemaHashAlgorithm,
		IntegrityHash:       info.IntegrityHash,
		CreatedAt:           createdAtText(info.CreatedAt),
		Metadata:            orEmptyMap(info.Metadata),
		Types:               info.Types,
		InstanceCounts:      info.InstanceCounts,
		TotalInstances:      info.TotalInstances,
		TotalEdges:          info.TotalEdges,
		DuplicateCount:      info.DuplicateCount,
		UnresolvedCount:     info.UnresolvedCount,
		Attestation:         newAttestationDTO(info.Attestation),
		FileSize:            fileSize,
		IntegrityStatus:     info.IntegrityStatus.String(),
	}
}

// dirEntryDTO mirrors ScanEntry for JSON output.
type dirEntryDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// FileSize is the file's size on disk, whether or not its header parsed.
	FileSize int64 `json:"file_size"`
	// ModTime is RFC 3339 in UTC at fixed width, empty when the file could not be stat'd.
	ModTime string     `json:"mod_time"`
	Header  *headerDTO `json:"header"`
	// Diagnostics is the entry's result in the wire every --json diagnostic document uses.
	Diagnostics json.RawMessage `json:"diagnostics"`
}

func diagnosticWire(result diag.Result) json.RawMessage {
	return cli.NewRenderer(cli.FormatJSON, false, true, nil, "").FormatResultJSON(result)
}

func runInfoDir(cmd *cobra.Command, sink *cli.DiagnosticSink, dirPath string) error {
	entries, result := scanDir(cmd.Context(), dirPath)
	sink.Add(result)
	if cli.Failed(result) {
		return cli.Exit(cli.ExitForResult(result))
	}

	sink.Flush()
	w := cmd.OutOrStdout()
	if sink.Format() == cli.FormatJSON {
		dtos := make([]dirEntryDTO, 0, len(entries))
		for _, entry := range entries {
			dtos = append(dtos, scanEntryToDTO(entry))
		}
		enc, err := json.MarshalIndent(dtos, "", "  ")
		if err != nil {
			return cli.Runtimef("encode JSON: %v", err)
		}
		fmt.Fprintln(w, string(enc))
		return dirEntriesExit(entries)
	}

	printDirEntries(w, dirPath, entries)
	return dirEntriesExit(entries)
}

// scanDir collects [snapshot.ScanDir]'s entries. A scan that ends early returns no entries and one fatal
// issue: E_CONTEXT_CANCELLED for a cancelled or expired context, E_SNAPSHOT_IO otherwise.
func scanDir(ctx context.Context, dir string) ([]snapshot.ScanEntry, diag.Result) {
	var entries []snapshot.ScanEntry
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		if err != nil {
			err = cli.NameOperand(err, dir)
			issue := diag.NewIssue(diag.Fatal, snapshot.E_SNAPSHOT_IO, err.Error())
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				issue = diagbuild.Cancelled(err, err.Error())
			}
			c := diag.NewCollector(diag.NoLimit)
			c.Collect(issue.WithDetail(diag.DetailKeyDetail, err.Error()).Build())
			return nil, c.Result()
		}
		entries = append(entries, entry)
	}
	return entries, diag.Result{}
}

// hashAlgorithmWarning returns the warning for a header whose schema hash algorithm this build does not read.
// A header read accepts such a document.
func hashAlgorithmWarning(h *snapshot.Header) (diag.Issue, bool) {
	if h == nil || h.SchemaHashAlgorithm == schema.StructuralHashVersion {
		return diag.Issue{}, false
	}
	return diag.NewIssue(diag.Warning, snapshot.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM,
		fmt.Sprintf("unrecognized schema hash algorithm version %d; schema hash verification skipped", h.SchemaHashAlgorithm)).
		WithDetail(diag.DetailKeyHashAlgorithm, strconv.Itoa(h.SchemaHashAlgorithm)).
		Build(), true
}

// headerResult is what a header read drew: the failures err holds, or the warning [hashAlgorithmWarning]
// builds.
func headerResult(h *snapshot.Header, err error) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Merge(cli.FailureIssues(err))
	if issue, ok := hashAlgorithmWarning(h); ok {
		c.Collect(issue)
	}
	return c.Result()
}

func entryResult(entry snapshot.ScanEntry) diag.Result {
	return headerResult(entry.Header, entry.Err)
}

// dirEntriesExit reports the failure a scanned directory's entries earn together. The entries' issues are in
// the report alone, so the exit states how many failed.
func dirEntriesExit(entries []snapshot.ScanEntry) error {
	results := make([]diag.Result, 0, len(entries))
	for _, entry := range entries {
		results = append(results, entryResult(entry))
	}
	code := cli.ExitForResult(cli.MergeResults(results...))
	if code == cli.ExitOK {
		return nil
	}
	failed := 0
	for _, result := range results {
		if cli.ExitForResult(result) != cli.ExitOK {
			failed++
		}
	}
	return cli.ExitBecause(code,
		fmt.Sprintf("%d of %d snapshot files failed; each entry's diagnostics are in the report", failed, len(entries)))
}

func scanEntryToDTO(entry snapshot.ScanEntry) dirEntryDTO {
	// Header is nil on an error-severity result.
	dto := dirEntryDTO{
		Name:        entry.Name,
		Path:        entry.Path,
		FileSize:    entry.FileSize,
		Header:      newHeaderDTO(entry.Header, entry.FileSize),
		Diagnostics: diagnosticWire(entryResult(entry)),
	}
	if !entry.ModTime.IsZero() {
		dto.ModTime = entry.ModTime.UTC().Format(modTimeLayout)
	}
	return dto
}

// firstWarning returns an entry's first warning for its row, or "".
func firstWarning(result diag.Result) string {
	for iss := range result.Issues() {
		if iss.Severity() == diag.Warning {
			return fmt.Sprintf("  %s: %s", iss.Code(), termtext.String(iss.Message()))
		}
	}
	return ""
}

// printDirEntries writes a tabular directory-scan summary. An entry that carries warnings alone reads "warn"
// and not "ok", since its schema identity could not be checked.
func printDirEntries(w interface{ Write([]byte) (int, error) }, dirPath string, entries []snapshot.ScanEntry) {
	fmt.Fprintf(w, "Directory: %s\n", termtext.String(dirPath))
	if len(entries) == 0 {
		fmt.Fprintf(w, "  (no .ys files)\n")
		return
	}
	var okCount, warnCount, malformedCount, ioCount, otherCount int
	for _, entry := range entries {
		result := entryResult(entry)
		if !cli.Failed(result) {
			status := "ok"
			if result.HasWarnings() {
				status, warnCount = "warn", warnCount+1
			} else {
				okCount++
			}
			created := createdAtText(entry.Header.CreatedAt)
			if created == "" {
				created = "not set"
			}
			fmt.Fprintf(w, "  %-40s  %-12sschema=%s  v%d  created=%s%s\n",
				termtext.String(entry.Name), status, termtext.String(entry.Header.SchemaName), entry.Header.Version,
				created, firstWarning(result))
			continue
		}
		var code diag.Code
		var msg string
		for iss := range result.Errors() {
			code = iss.Code()
			msg = termtext.String(iss.Message())
			break
		}
		switch code {
		case snapshot.E_SNAPSHOT_MALFORMED:
			malformedCount++
			fmt.Fprintf(w, "  %-40s  %-12s%s: %s\n", termtext.String(entry.Name), "malformed", code, msg)
		case snapshot.E_SNAPSHOT_IO:
			ioCount++
			fmt.Fprintf(w, "  %-40s  %-12s%s: %s\n", termtext.String(entry.Name), "io-error", code, msg)
		default:
			otherCount++
			fmt.Fprintf(w, "  %-40s  %-12s%s: %s\n", termtext.String(entry.Name), "error", code, msg)
		}
	}
	fmt.Fprintf(w, "\nSummary: %d ok", okCount)
	if warnCount > 0 {
		fmt.Fprintf(w, ", %d warn", warnCount)
	}
	if malformedCount > 0 {
		fmt.Fprintf(w, ", %d malformed", malformedCount)
	}
	if ioCount > 0 {
		fmt.Fprintf(w, ", %d I/O-error", ioCount)
	}
	if otherCount > 0 {
		fmt.Fprintf(w, ", %d other", otherCount)
	}
	fmt.Fprintf(w, ", %d scanned\n", len(entries))
}
