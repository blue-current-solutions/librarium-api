// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/fireball1725/librarium-api/internal/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SeriesArcRepo struct {
	db *pgxpool.Pool
}

func NewSeriesArcRepo(db *pgxpool.Pool) *SeriesArcRepo {
	return &SeriesArcRepo{db: db}
}

func (r *SeriesArcRepo) List(ctx context.Context, seriesID uuid.UUID) ([]*models.SeriesArc, error) {
	const q = `
		SELECT a.id, a.series_id, a.name, COALESCE(a.description, ''),
		       a.position, a.vol_start, a.vol_end, a.created_at, a.updated_at,
		       (SELECT COUNT(*) FROM book_series bs WHERE bs.arc_id = a.id) AS book_count
		FROM series_arcs a
		WHERE a.series_id = $1
		ORDER BY a.position, a.name`
	rows, err := r.db.Query(ctx, q, seriesID)
	if err != nil {
		return nil, fmt.Errorf("listing series arcs: %w", err)
	}
	defer rows.Close()

	out := []*models.SeriesArc{}
	for rows.Next() {
		arc, err := scanSeriesArc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, arc)
	}
	return out, rows.Err()
}

func (r *SeriesArcRepo) FindByID(ctx context.Context, id uuid.UUID) (*models.SeriesArc, error) {
	const q = `
		SELECT a.id, a.series_id, a.name, COALESCE(a.description, ''),
		       a.position, a.vol_start, a.vol_end, a.created_at, a.updated_at,
		       (SELECT COUNT(*) FROM book_series bs WHERE bs.arc_id = a.id) AS book_count
		FROM series_arcs a
		WHERE a.id = $1`
	arc, err := scanSeriesArc(r.db.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("finding series arc: %w", err)
	}
	return arc, nil
}

func (r *SeriesArcRepo) Create(ctx context.Context, id, seriesID uuid.UUID, name, description string, position float64, volStart, volEnd *float64) (*models.SeriesArc, error) {
	const q = `
		INSERT INTO series_arcs (id, series_id, name, description, position, vol_start, vol_end)
		VALUES ($1, $2, $3, NULLIF($4,''), $5, $6, $7)`
	if _, err := r.db.Exec(ctx, q, id, seriesID, name, description, position, volStart, volEnd); err != nil {
		return nil, fmt.Errorf("inserting series arc: %w", err)
	}
	return r.FindByID(ctx, id)
}

func (r *SeriesArcRepo) Update(ctx context.Context, id uuid.UUID, name, description string, position float64, volStart, volEnd *float64) (*models.SeriesArc, error) {
	const q = `
		UPDATE series_arcs
		SET name        = $2,
		    description = NULLIF($3, ''),
		    position    = $4,
		    vol_start   = $5,
		    vol_end     = $6,
		    updated_at  = NOW()
		WHERE id = $1`
	result, err := r.db.Exec(ctx, q, id, name, description, position, volStart, volEnd)
	if err != nil {
		return nil, fmt.Errorf("updating series arc: %w", err)
	}
	if result.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return r.FindByID(ctx, id)
}

func (r *SeriesArcRepo) Delete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.Exec(ctx, `DELETE FROM series_arcs WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("deleting series arc: %w", err)
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// uniqueArcSQL returns an arc only when exactly one bounded range covers the
// membership's (stored) start position. An overlapping range is ambiguous.
func uniqueArcSQL(seriesID, position string) string {
	return `(SELECT (array_agg(a.id))[1] FROM series_arcs a
		WHERE a.series_id = ` + seriesID + ` AND ` + position + ` BETWEEN a.vol_start AND a.vol_end
		HAVING COUNT(*) = 1)`
}

// ApplyProposal adds the selected arcs, retaining existing same-name arcs and
// their assignments. Assigning existing unsorted books is a separate opt-in:
// we cannot tell whether a previously NULL arc_id was set deliberately.
func (r *SeriesArcRepo) ApplyProposal(ctx context.Context, seriesID uuid.UUID, arcs []models.ProposedArc, assignBooks bool) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		added := make([]uuid.UUID, 0, len(arcs))
		for _, arc := range arcs {
			id := uuid.New()
			result, err := tx.Exec(ctx, `INSERT INTO series_arcs (id, series_id, name, position, vol_start, vol_end)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (series_id, name) DO NOTHING`,
				id, seriesID, arc.Name, arc.Position, arc.VolStart, arc.VolEnd)
			if err != nil {
				return fmt.Errorf("inserting proposed series arc: %w", err)
			}
			if result.RowsAffected() != 0 {
				added = append(added, id)
			}
		}
		if !assignBooks || len(added) == 0 {
			return nil
		}
		// Evaluate uniqueness against ALL arcs, including previous arcs and
		// every accepted proposal, before filtering to newly added targets.
		_, err := tx.Exec(ctx, `UPDATE book_series bs SET arc_id = candidate.arc_id
			FROM (SELECT u.book_id, `+uniqueArcSQL("u.series_id", "u.position")+` AS arc_id
			      FROM book_series u WHERE u.series_id = $1 AND u.arc_id IS NULL) candidate
			WHERE bs.series_id = $1 AND bs.book_id = candidate.book_id
			  AND bs.arc_id IS NULL AND candidate.arc_id = ANY($2)`, seriesID, added)
		if err != nil {
			return fmt.Errorf("assigning books to proposed series arcs: %w", err)
		}
		return nil
	})
}

func scanSeriesArc(s scanner) (*models.SeriesArc, error) {
	var (
		pgID       pgtype.UUID
		pgSeriesID pgtype.UUID
		pgVolStart pgtype.Numeric
		pgVolEnd   pgtype.Numeric
		arc        models.SeriesArc
	)
	err := s.Scan(
		&pgID, &pgSeriesID, &arc.Name, &arc.Description,
		&arc.Position, &pgVolStart, &pgVolEnd, &arc.CreatedAt, &arc.UpdatedAt,
		&arc.BookCount,
	)
	if err != nil {
		return nil, err
	}
	arc.ID = uuid.UUID(pgID.Bytes)
	arc.SeriesID = uuid.UUID(pgSeriesID.Bytes)
	if pgVolStart.Valid {
		f, _ := pgVolStart.Float64Value()
		v := f.Float64
		arc.VolStart = &v
	}
	if pgVolEnd.Valid {
		f, _ := pgVolEnd.Float64Value()
		v := f.Float64
		arc.VolEnd = &v
	}
	return &arc, nil
}
