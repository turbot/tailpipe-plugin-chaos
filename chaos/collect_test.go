package chaos

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/stretchr/testify/require"

	"github.com/turbot/tailpipe-plugin-sdk/context_values"
	"github.com/turbot/tailpipe-plugin-sdk/table"
	"github.com/turbot/tailpipe-plugin-sdk/types"
)

// TestCollectEachTable runs every table through the SDK's own collector (the code the SDK move changed):
// it finds the table's source, collects the rows, enriches them and writes them as JSONL. The rows read
// back must be the ones the source makes, carrying the fields the SDK and the table set.
func TestCollectEachTable(t *testing.T) {
	// the date_time source always makes 100 rows; the others make the row_count they are given
	for _, tc := range []struct {
		table string
		rows  int
	}{
		{"chaos_all_columns", 3},
		{"chaos_date_time", 100},
		{"chaos_struct_columns", 3},
	} {
		t.Run(tc.table, func(t *testing.T) {
			// NewPlugin builds the plugin the way the host does; the tables and sources register in init
			_, err := NewPlugin()
			require.NoError(t, err)

			dir := t.TempDir()
			const executionId = "test-execution"
			req := &types.CollectRequest{
				TableName:           tc.table,
				PartitionName:       "p1",
				ExecutionId:         executionId,
				CollectionTempDir:   dir,
				CollectionStatePath: filepath.Join(dir, "state.json"),
				// the source is named like the table: each table's default source is its own
				SourceData: types.NewSourceConfigData(
					[]byte("row_count = 3\n"),
					hcl.Range{Filename: "test.tpc", Start: hcl.Pos{Line: 1, Column: 1}, End: hcl.Pos{Line: 2, Column: 1, Byte: 14}},
					tc.table),
				ConnectionData: types.NewConnectionConfigData([]byte(""), hcl.Range{}, "chaos"),
				TempDirMaxMb:   1000,
				From:           time.Now().Add(-24 * time.Hour),
				To:             time.Now(),
			}

			ctx := context_values.WithExecutionId(context.Background(), executionId)
			collector, err := table.Factory.GetCollector(req)
			require.NoError(t, err)
			require.NoError(t, collector.Init(ctx, req))
			count, _, err := collector.Collect(ctx)
			require.NoError(t, err)
			require.EqualValues(t, tc.rows, count)

			got := readJSONL(t, dir)
			require.Len(t, got, tc.rows)
			for i, row := range got {
				for _, field := range []string{"tp_id", "tp_timestamp", "tp_ingest_timestamp", "tp_date", "tp_source_type"} {
					require.NotEmpty(t, row[field], "row %d: %s", i, field)
				}
				require.Equal(t, tc.table, row["tp_table"], "row %d: tp_table", i)
				// tp_partition comes from the SDK: no table sets it
				require.Equal(t, "p1", row["tp_partition"], "row %d: tp_partition", i)
				// tp_index went with the move to the DuckDB-free SDK: the tables no longer set it
				require.NotContains(t, row, "tp_index", "row %d", i)
			}
		})
	}
}

// readJSONL returns every row of every .jsonl file under dir.
func readJSONL(t *testing.T, dir string) []map[string]any {
	t.Helper()
	var out []map[string]any
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		s := bufio.NewScanner(f)
		s.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
		for s.Scan() {
			var row map[string]any
			if err := json.Unmarshal(s.Bytes(), &row); err != nil {
				return err
			}
			out = append(out, row)
		}
		return s.Err()
	})
	require.NoError(t, err)
	return out
}
