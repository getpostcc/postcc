package logging

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProblemLogKeepsWarningsAndErrorsWithTheSameRedaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "errors.log")
	var output bytes.Buffer
	logger, err := NewWithProblemLog(&output, path, "openpost", "revision-1")
	require.NoError(t, err)

	logger.Info("request_served", "path", "/api/v1/workspaces")
	logger.Slog().Warn("api request hit a busy database", "status", 503)
	logger.Slog().With("job", "publish").Error("job failed", "error", "provider said token=provider-secret")

	all := decodeRecords(t, output.Bytes())
	require.Len(t, all, 3, "standard output keeps every record")

	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	problems := decodeRecords(t, contents)
	require.Len(t, problems, 2, "the file holds warnings and errors only")
	require.Equal(t, "WARN", problems[0]["severity"])
	require.Equal(t, "api request hit a busy database", problems[0]["event"])
	require.Equal(t, "ERROR", problems[1]["severity"])
	require.Equal(t, "publish", problems[1]["job"], "attributes added with With reach the file")
	require.Equal(t, "revision-1", problems[1]["revision"])
	require.NotContains(t, string(contents), "provider-secret")
	require.Contains(t, string(contents), redactedValue)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Zero(t, info.Mode().Perm()&0o007, "the file is not readable by everyone")
}

// Most of the server logs through the standard library, without levels. A line
// that reports a failure is kept; routine lines are not.
func TestProblemLogKeepsStandardLibraryLinesThatReportAFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "errors.log")
	var output bytes.Buffer
	logger, err := NewWithProblemLog(&output, path, "openpost", "revision-1")
	require.NoError(t, err)

	routine := []string{
		"[Worker w-1] processing job: 7859868e (Type: tracked_link_sweep)",
		"[Worker w-1] job 7859868e completed successfully",
		"[Worker w-1] processing job: 1b2c3d4e (Type: retry_failed_renditions)",
		"Worker w-1 started; idle safety poll every 30s",
	}
	failures := []string{
		"password reset delivery failed for user 47e5f333: connect to SMTP server: dial tcp 127.0.0.1:2525: connect: connection refused",
		"WARNING: X is configured with OAuth 1.0a only.",
		"[Worker w-1] job 9f8e7d6c lost its lease; the new owner finishes it",
		"could not refresh the analytics snapshot: context deadline exceeded",
		"Error syncing engagement for account 12",
	}
	for _, line := range append(append([]string{}, routine...), failures...) {
		_, err := logger.LegacyWriter().Write([]byte(line + "\n"))
		require.NoError(t, err)
	}

	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	kept := decodeRecords(t, contents)
	require.Len(t, kept, len(failures))
	for index, record := range kept {
		require.Equal(t, "WARN", record["severity"])
		require.Equal(t, failures[index], record["message"])
	}
	require.Len(t, decodeRecords(t, output.Bytes()), len(routine)+len(failures))
}

func TestProblemLogSetsAFullFileAsideOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "errors.log")
	first, err := openRotatingFile(path, 100)
	require.NoError(t, err)
	// A second process with the same file open, as the worker role has.
	second, err := openRotatingFile(path, 100)
	require.NoError(t, err)
	line := func(label string) []byte { return []byte(label + strings.Repeat("x", 58) + "\n") }

	_, err = first.Write(line("a"))
	require.NoError(t, err)
	_, err = first.Write(line("b"))
	require.NoError(t, err, "the second line does not fit, so the first is set aside")
	// The other process still holds the file that was set aside. It follows
	// the name to the new file instead of setting that one aside as well.
	_, err = second.Write(line("c"))
	require.NoError(t, err)

	current, err := os.ReadFile(path)
	require.NoError(t, err)
	aside, err := os.ReadFile(path + ".1")
	require.NoError(t, err)
	require.Equal(t, string(line("a")), string(aside))
	require.Equal(t, string(line("b"))+string(line("c")), string(current))

	_, err = second.Write(line("d"))
	require.NoError(t, err)
	aside, err = os.ReadFile(path + ".1")
	require.NoError(t, err)
	require.Equal(t, string(line("b"))+string(line("c")), string(aside), "only one earlier file is kept")

	// A file an operator removed is started again.
	require.NoError(t, os.Remove(path))
	_, err = first.Write(line("e"))
	require.NoError(t, err)
	current, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(line("e")), string(current))
}

func TestProblemLogReportsAFileItCannotOpen(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocked, nil, 0o600))
	_, err := NewWithProblemLog(&bytes.Buffer{}, filepath.Join(blocked, "errors.log"), "openpost", "revision-1")
	require.Error(t, err)
}
