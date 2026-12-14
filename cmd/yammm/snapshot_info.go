package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/termtext"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func newSnapshotInfoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "info [<snapshot.ys>]",
		Short: "Print summary information about a snapshot file or directory of snapshots",
		Long: "Read metadata and statistics from a .ys file without loading the schema. " +
			"Pass --header-only to read only the header and the types table, skipping the instance body and " +
			"integrity check — useful for dispatch-style workloads scanning many files. " +
			"Pass --dir <path> to iterate the .ys files of a directory that the scan admits (header-only; " +
			"mutually exclusive with the positional file argument).",
		Args: cobra.MaximumNArgs(1),
		RunE: withDiagnostics(runSnapshotInfo),
	}
	cmd.Flags().Bool("header-only", false,
		"read header only (skip instance body and integrity check; cost is the header and the types table, typically < 1 KiB per file)")
	cmd.Flags().String("dir", "",
		"scan the .ys files of the given directory that the scan admits (header-only; mutually exclusive with the positional file argument)")
	return cmd
}

func runSnapshotInfo(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	if cmd.Flags().Changed("dir") {
		dirPath, _ := cmd.Flags().GetString("dir")
		if len(args) > 0 {
			return cli.Usagef("--dir is mutually exclusive with a positional file argument")
		}
		if err := cli.CheckOperand("snapshot directory", dirPath); err != nil {
			return err
		}
		return runSnapshotInfoDir(cmd, sink, dirPath)
	}
	if len(args) == 0 {
		return cli.Usagef("either --dir or a positional .ys file is required")
	}
	if err := cli.CheckOperand("snapshot file", args[0]); err != nil {
		return err
	}
	// What the read draws names the file relative to where info was run.
	if wd, err := os.Getwd(); err == nil {
		sink.SetSource(nil, wd)
	}

	f, err := cli.Open(args[0])
	if err != nil {
		return cli.Runtimef("open file: %v", err)
	}
	defer f.Close()
	size := statSize(f)
	r := cli.SpelledReader(f, args[0])

	if headerOnly, _ := cmd.Flags().GetBool("header-only"); headerOnly {
		header, err := snapshot.ReadHeader(cmd.Context(), r)
		if err != nil {
			return sink.AddSnapshotRead(args[0], err)
		}
		sink.Add(cli.PlaceIn(args[0], headerResult(header, nil)))

		sink.Flush()
		w := cmd.OutOrStdout()
		dto := newHeaderDTO(header, size)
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

	data, err := io.ReadAll(r)
	if err != nil {
		return cli.Runtimef("read file: %v", err)
	}

	// A document that decodes and fails a structural check has a summary
	// beside its errors: the summary prints, and the result decides the exit.
	info, statErr := snapshot.Stat(cmd.Context(), data)
	exit := sink.AddSnapshotRead(args[0], statErr)
	if info == nil {
		return exit
	}

	sink.Flush()
	w := cmd.OutOrStdout()
	dto := newInfoDTO(info, size)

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

// statSize reports a regular file's size, or zero for any other handle: a
// pipe's Size is the count of its unread bytes, not the document's. Every mode
// reports this size, the one [snapshot.ScanEntry.FileSize] reports for --dir.
func statSize(f *os.File) int64 {
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return 0
	}
	return stat.Size()
}

// printInfo and printHeader read the DTO the JSON mode marshals, so
// a field one mode reports the other reports too. Every text read from the
// document is written through [termtext.String], so no byte of a .ys acts on
// the terminal.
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

// printAttestation renders the header's validity claim, or names its
// absence: a document written from a snapshot that holds no claim states none.
func printAttestation(w interface{ Write([]byte) (int, error) }, att *attestationDTO) {
	if att == nil {
		fmt.Fprintf(w, "  Attested:   not stated\n")
		return
	}
	fmt.Fprintf(w, "  Attested:   values=%t associations=%t\n", att.Values, att.Associations)
}

// modTimeLayout renders a modification time at fixed width, so the key sorts
// as text in the order the times sort. RFC 3339 Nano trims trailing zeros,
// which puts a whole-second stamp above one recorded microseconds later.
const modTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// formatMetadata renders annotation pairs in key order. Map iteration is
// randomized, so an unsorted walk reports one file two ways on consecutive
// runs and no diff of two reports means anything.
func formatMetadata(metadata map[string]string) string {
	pairs := make([]string, 0, len(metadata))
	for _, k := range slices.Sorted(maps.Keys(metadata)) {
		pairs = append(pairs, k+"="+metadata[k])
	}
	return strings.Join(pairs, ", ")
}

// The CLI owns the JSON shape of every `snapshot info` mode: the library's
// Header and Info carry no json tags, so marshalling them directly
// published Go field names as a wire contract. These types are the only thing
// marshalled, snake_case in all three modes; a --dir entry's diagnostics is
// diag's own wire, the object the diagnostic stream carries.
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

// orEmptyMap writes absent metadata as an empty object, as types is written, so
// one object never answers "none" two ways.
func orEmptyMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// createdAtText renders a header's created_at in RFC 3339 at the precision it
// holds, and the zero time, which stands for none, as "".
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

// newHeaderDTO takes the size from the caller, since a header carries none.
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

// dirEntryDTO mirrors ScanEntry for JSON output: the per-file basename, the
// header (nil on failure), and the entry's result.
type dirEntryDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// FileSize is the file's size on disk, whether or not its header parsed: a
	// corrupt file still occupies disk.
	FileSize int64 `json:"file_size"`
	// ModTime is RFC 3339 in UTC at fixed width, empty when the file could not
	// be stat'd — a zero time would sort first and corrupt orderings.
	ModTime string     `json:"mod_time"`
	Header  *headerDTO `json:"header"`
	// Diagnostics is the entry's result in the wire every --json
	// diagnostic document uses: every detail, and the truncation state.
	Diagnostics json.RawMessage `json:"diagnostics"`
}

// diagnosticWire renders a result as the diagnostic stream's JSON wire, which
// reads no renderer state beyond the format.
func diagnosticWire(result diag.Result) json.RawMessage {
	return cli.NewRenderer(cli.FormatJSON, false, true, nil, "").FormatResultJSON(result)
}

func runSnapshotInfoDir(cmd *cobra.Command, sink *cli.DiagnosticSink, dirPath string) error {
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

// scanDir collects [snapshot.ScanDir]'s entries, each holding what its file
// drew. A scan that ends early returns no entries and one fatal issue with the
// error as a detail: E_CONTEXT_CANCELLED for a cancelled or expired context,
// E_SNAPSHOT_IO otherwise.
func scanDir(ctx context.Context, dir string) ([]snapshot.ScanEntry, diag.Result) {
	var entries []snapshot.ScanEntry
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		if err != nil {
			err = cli.NameOperand(err, dir)
			issue := diag.NewIssue(diag.Fatal, diag.E_SNAPSHOT_IO, err.Error())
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

// hashAlgorithmWarning returns the warning a header earns whose schema hash
// algorithm this build does not read, and false for any other header. A header
// read accepts such a document, so the warning is what keeps a dispatch
// workload from calling it healthy.
func hashAlgorithmWarning(h *snapshot.Header) (diag.Issue, bool) {
	if h == nil || h.SchemaHashAlgorithm == schema.StructuralHashVersion {
		return diag.Issue{}, false
	}
	return diag.NewIssue(diag.Warning, diag.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM,
		fmt.Sprintf("unrecognized schema hash algorithm version %d; schema hash verification skipped", h.SchemaHashAlgorithm)).
		WithDetail(diag.DetailKeyHashAlgorithm, strconv.Itoa(h.SchemaHashAlgorithm)).
		Build(), true
}

// headerResult is what a header read drew: the failures err holds, or the
// warning [hashAlgorithmWarning] builds from the header it returned. An err
// that holds no [diag.ResultError] breaks [snapshot.ReadHeader]'s contract and
// reads as an E_INTERNAL failure.
func headerResult(h *snapshot.Header, err error) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Merge(cli.FailureIssues(err))
	if issue, ok := hashAlgorithmWarning(h); ok {
		c.Collect(issue)
	}
	return c.Result()
}

// entryResult is what a scanned file drew, as [headerResult] states it.
func entryResult(entry snapshot.ScanEntry) diag.Result {
	return headerResult(entry.Header, entry.Err)
}

// dirEntriesExit reports the failure a scanned directory earns.
//
// scanDir's own result covers reading the directory, not reading the files
// in it, so gating on that alone exits 0 over a directory whose every entry is
// malformed — while the same file named on its own exits 1. The entries'
// results decide together, so an I/O failure outranks a malformed file as it
// does everywhere else. The entries' issues are in the report alone, so the
// exit states how many entries failed.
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
	// Header is nil by contract on an error-severity result.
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

// firstWarning names a warned entry's first warning for its row, and is empty
// for an entry without one.
func firstWarning(result diag.Result) string {
	for iss := range result.Issues() {
		if iss.Severity() == diag.Warning {
			return fmt.Sprintf("  %s: %s", iss.Code(), termtext.String(iss.Message()))
		}
	}
	return ""
}

// printDirEntries writes a tabular directory-scan summary.
//
// An entry carrying warnings alone reads "warn" rather than "ok": the header
// parsed, so the row prints the same fields, but a scan that calls a file whose
// schema identity could not be checked healthy is the one place a dispatch
// workload would never look again.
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
		// Surface the first error code and message.
		var code diag.Code
		var msg string
		for iss := range result.Errors() {
			code = iss.Code()
			msg = termtext.String(iss.Message())
			break
		}
		switch code {
		case diag.E_SNAPSHOT_MALFORMED:
			malformedCount++
			fmt.Fprintf(w, "  %-40s  %-12s%s: %s\n", termtext.String(entry.Name), "malformed", code, msg)
		case diag.E_SNAPSHOT_IO:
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
