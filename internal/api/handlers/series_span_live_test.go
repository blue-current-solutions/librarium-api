// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/fireball1725/librarium-api/internal/service"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSpanHTTPStoragePrecision(t *testing.T) {
	dsn := os.Getenv("LIBRARIUM_TEST_DSN")
	if dsn == "" {
		t.Skip("set LIBRARIUM_TEST_DSN to run")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var lib, mt uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM libraries LIMIT 1`).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types LIMIT 1`).Scan(&mt); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	seriesID, arcID, bookID := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO series (id, library_id, name) VALUES ($1,$2,'Span API precision')`, seriesID, lib)
	t.Cleanup(func() { exec(`DELETE FROM series WHERE id=$1`, seriesID) })
	exec(`INSERT INTO books (id,title,media_type_id) VALUES ($1,'Omnibus precision fixture',$2)`, bookID, mt)
	t.Cleanup(func() { exec(`DELETE FROM books WHERE id=$1`, bookID) })
	exec(`INSERT INTO series_arcs (id,series_id,name,vol_start,vol_end) VALUES ($1,$2,'First arc',1,1)`, arcID, seriesID)
	h := NewSeriesHandler(service.NewSeriesService(repository.NewSeriesRepo(pool), repository.NewSeriesArcRepo(pool), repository.NewSeriesVolumesRepo(pool), repository.NewTagRepo(pool)), nil)
	for _, tc := range []struct {
		fields   string
		status   int
		pos      float64
		end      float64
		assigned bool
	}{
		{`"position":1.01,"position_end":1.04`, 204, 1, 0, true},
		{`"position":1.04,"position_end":1.01`, 204, 1, 0, true},
		{`"position":1.01,"position_end":2.45`, 204, 1, 2.5, true},
		{`"position":1.14`, 204, 1.1, 2.5, true},
		{`"position":1.05,"position_end":1.04`, 400, 1.1, 2.5, true},
		{`"position":99999.95`, 400, 1.1, 2.5, true},
		{`"position":1,"position_end":100000`, 400, 1.1, 2.5, true},
		{`"position":1,"arc_id":""`, 204, 1, 2.5, false},
		{`"position":1,"position_end":null`, 204, 1, 0, false},
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"book_id":%q,%s}`, bookID.String(), tc.fields)))
		req.SetPathValue("series_id", seriesID.String())
		w := httptest.NewRecorder()
		h.UpsertSeriesBook(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s: got HTTP %d %s; want %d", tc.fields, w.Code, w.Body.String(), tc.status)
		}
		var pos, end float64
		var arc *uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT position,COALESCE(position_end,0),arc_id FROM book_series WHERE book_id=$1 AND series_id=$2`, bookID, seriesID).Scan(&pos, &end, &arc); err != nil {
			t.Fatal(err)
		}
		if pos != tc.pos || end != tc.end || (arc != nil) != tc.assigned || arc != nil && *arc != arcID {
			t.Errorf("%s: got row %g to %g, arc %v; want %g to %g, assigned=%t", tc.fields, pos, end, arc, tc.pos, tc.end, tc.assigned)
		}
	}
}
