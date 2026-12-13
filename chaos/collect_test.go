package chaos

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/turbot/tailpipe-plugin-chaos/rows"
	"github.com/turbot/tailpipe-plugin-chaos/sources/all_columns"
	"github.com/turbot/tailpipe-plugin-chaos/sources/date_time"
	"github.com/turbot/tailpipe-plugin-chaos/sources/struct_columns"
	ac "github.com/turbot/tailpipe-plugin-chaos/tables/all_columns"
	dt "github.com/turbot/tailpipe-plugin-chaos/tables/date_time"
	sc "github.com/turbot/tailpipe-plugin-chaos/tables/struct_columns"
	"github.com/turbot/tailpipe-plugin-sdk/context_values"
	"github.com/turbot/tailpipe-plugin-sdk/events"
	"github.com/turbot/tailpipe-plugin-sdk/schema"
)

// rowCollector is the observer a table would be: it keeps every row a source raises through the SDK's
// own OnRow path, so the test sees exactly what the SDK hands to a table.
type rowCollector struct {
	mu   sync.Mutex
	rows []*events.RowExtracted
}

func (c *rowCollector) Notify(_ context.Context, e events.Event) error {
	r, ok := e.(*events.RowExtracted)
	if !ok {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows = append(c.rows, r)
	return nil
}

// A source with no row count collects 10 rows, the default that Validate gives an empty config.
const defaultRows = 10

func collectCtx() context.Context {
	return context_values.WithExecutionId(context.Background(), "test-execution")
}

// requireEnriched checks the fields every table sets in EnrichRow, and that the row still marshals
// (the SDK writes each row to JSONL).
func requireEnriched(t *testing.T, row any, c schema.CommonFields, sourceType string) {
	t.Helper()
	require.NotEmpty(t, c.TpID, "tp_id")
	require.False(t, c.TpTimestamp.IsZero(), "tp_timestamp")
	require.False(t, c.TpIngestTimestamp.IsZero(), "tp_ingest_timestamp")
	require.False(t, c.TpDate.IsZero(), "tp_date")
	require.Equal(t, sourceType, c.TpSourceType, "tp_source_type")
	require.NotNil(t, c.TpSourceName, "tp_source_name")

	b, err := json.Marshal(row)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	require.Equal(t, c.TpID, m["tp_id"])
	// tp_index was removed from the rows with the move to SDK v0.11.0: the SDK now sets tp_partition
	require.NotContains(t, m, "tp_index")
}

func TestCollectAllColumns(t *testing.T) {
	src := &all_columns.AllColumnsSource{}
	src.Config = &all_columns.AllColumnsSourceConfig{}
	require.NoError(t, src.Config.Validate())
	obs := &rowCollector{}
	require.NoError(t, src.AddObserver(obs))

	require.NoError(t, src.Collect(collectCtx()))
	require.Len(t, obs.rows, defaultRows)

	tbl := &ac.AllColumnsTable{}
	for i, e := range obs.rows {
		raw, ok := e.Row.(*rows.AllColumns)
		require.True(t, ok, "row %d is %T", i, e.Row)
		require.Equal(t, i+1, raw.Id)
		require.Len(t, raw.IntArray, 3)
		require.Len(t, raw.Varchar, 10)

		row, err := tbl.EnrichRow(raw, e.SourceEnrichment)
		require.NoError(t, err)
		requireEnriched(t, row, row.CommonFields, all_columns.AllColumnsSourceIdentifier)
	}
}

func TestCollectDateTime(t *testing.T) {
	src := &date_time.DateTimeSource{}
	src.Config = &date_time.DateTimeSourceConfig{}
	require.NoError(t, src.Config.Validate())
	obs := &rowCollector{}
	require.NoError(t, src.AddObserver(obs))

	require.NoError(t, src.Collect(collectCtx()))
	// the date_time source always makes 100 rows, 4 days apart, from 2006-01-02
	require.Len(t, obs.rows, 100)

	tbl := &dt.DateTimeTable{}
	start := time.Date(2006, 1, 2, 15, 4, 5, 0, time.UTC)
	for i, e := range obs.rows {
		raw, ok := e.Row.(*rows.DateTime)
		require.True(t, ok, "row %d is %T", i, e.Row)
		require.Equal(t, start.Add(time.Duration(i)*4*24*time.Hour), raw.Timestamp)

		row, err := tbl.EnrichRow(raw, e.SourceEnrichment)
		require.NoError(t, err)
		require.Equal(t, raw.Id, row.TpID)
		require.Equal(t, raw.Timestamp, row.TpTimestamp)
		requireEnriched(t, row, row.CommonFields, date_time.DateTimeSourceIdentifier)
	}
}

func TestCollectStructColumns(t *testing.T) {
	src := &struct_columns.StructColumnsSource{}
	src.Config = &struct_columns.StructColumnsSourceConfig{}
	require.NoError(t, src.Config.Validate())
	obs := &rowCollector{}
	require.NoError(t, src.AddObserver(obs))

	require.NoError(t, src.Collect(collectCtx()))
	require.Len(t, obs.rows, defaultRows)

	tbl := &sc.StructColumnsTable{}
	for i, e := range obs.rows {
		raw, ok := e.Row.(*rows.StructColumns)
		require.True(t, ok, "row %d is %T", i, e.Row)
		require.Equal(t, fmt.Sprintf("row-%d", i+1), raw.Identifier)

		row, err := tbl.EnrichRow(raw, e.SourceEnrichment)
		require.NoError(t, err)
		requireEnriched(t, row, row.CommonFields, struct_columns.StructColumnsSourceIdentifier)
	}
}

// A source that cannot raise a row (no execution id) must fail the collection, never report success.
func TestCollectFailsWithoutExecutionId(t *testing.T) {
	src := &all_columns.AllColumnsSource{}
	src.Config = &all_columns.AllColumnsSourceConfig{RowCount: 1}
	require.Error(t, src.Collect(context.Background()))
}
