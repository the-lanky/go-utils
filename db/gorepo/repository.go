// Package gorepo provides generic GORM repositories that join context transactions.
package gorepo

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNotFound reports a missing row and wraps gorm.ErrRecordNotFound.
var ErrNotFound = fmt.Errorf("gorepo: %w", gorm.ErrRecordNotFound)

// Repository operates on a GORM model struct T. Embed it to add model-specific queries.
type Repository[T any] struct {
	db *gorm.DB
}

// New creates a repository on db.
func New[T any](db *gorm.DB) *Repository[T] {
	return &Repository[T]{db: db}
}

// DB returns the underlying GORM handle, or the active transaction for ctx.
func (r *Repository[T]) DB(ctx context.Context) *gorm.DB {
	return gopostgres.Conn(ctx, r.db)
}

// Find retrieves a row by its primary key.
func (r *Repository[T]) Find(ctx context.Context, id any, scopes ...Scope) (T, error) {
	var row T
	err := r.query(ctx, scopes).Where(primaryKey(id)).Take(&row).Error
	return row, mapError(err)
}

// First retrieves the first row matching scopes, with GORM's primary key order.
func (r *Repository[T]) First(ctx context.Context, scopes ...Scope) (T, error) {
	var row T
	err := r.query(ctx, scopes).First(&row).Error
	return row, mapError(err)
}

// List retrieves all rows matching scopes.
func (r *Repository[T]) List(ctx context.Context, scopes ...Scope) ([]T, error) {
	rows := make([]T, 0)
	err := r.query(ctx, scopes).Find(&rows).Error
	return rows, err
}

// Paginate returns a page and the total matching rows before pagination.
// Pass OrderBy(page.Sort, allowed) as a scope to apply request sorting.
// A primary key order breaks ties so pagination is stable.
func (r *Repository[T]) Paginate(ctx context.Context, page gorequest.PageQuery, scopes ...Scope) ([]T, int64, error) {
	if page.PerPage <= 0 || page.Offset < 0 {
		return nil, 0, errors.New("gorepo: invalid pagination limit or offset")
	}
	query := r.query(ctx, scopes)
	total, err := count(query)
	if err != nil {
		return nil, 0, err
	}
	rows := make([]T, 0)
	err = query.Order(clause.OrderByColumn{Column: clause.PrimaryColumn}).
		Limit(page.PerPage).Offset(-1).Offset(page.Offset).Find(&rows).Error
	return rows, total, err
}

// Create inserts model and fills generated fields using GORM.
func (r *Repository[T]) Create(ctx context.Context, model *T) error {
	return r.DB(ctx).Create(model).Error
}

// Update writes a model's nonzero fields using its primary key.
// Use Updates for explicit zero values. The model must have all primary key fields set.
func (r *Repository[T]) Update(ctx context.Context, model *T) error {
	query := r.DB(ctx)
	stmt := &gorm.Statement{DB: query}
	if model == nil {
		return gorm.ErrInvalidData
	}
	if err := stmt.Parse(model); err != nil {
		return err
	}
	if len(stmt.Schema.PrimaryFields) == 0 {
		return gorm.ErrMissingWhereClause
	}
	for _, field := range stmt.Schema.PrimaryFields {
		value, zero := field.ValueOf(ctx, reflect.ValueOf(model).Elem())
		if zero {
			return gorm.ErrMissingWhereClause
		}
		query = query.Where(clause.Eq{Column: clause.Column{Name: field.DBName}, Value: value})
	}
	result := query.Session(&gorm.Session{}).Model(model).Updates(model)
	if result.Error != nil || result.RowsAffected != 0 {
		return writeError(result)
	}
	// GORM may skip the UPDATE when there are no nonzero fields to write.
	return mapError(query.Take(new(T)).Error)
}

// Updates writes the supplied fields for id, including explicit zero values.
func (r *Repository[T]) Updates(ctx context.Context, id any, fields map[string]any) error {
	if len(fields) == 0 {
		_, err := r.Find(ctx, id)
		return err
	}
	return writeError(r.query(ctx, nil).Where(primaryKey(id)).Updates(fields))
}

// Delete deletes the row for id, honoring GORM soft delete behavior.
func (r *Repository[T]) Delete(ctx context.Context, id any) error {
	return writeError(r.query(ctx, nil).Where(primaryKey(id)).Delete(new(T)))
}

// Exists reports whether id matches a row.
func (r *Repository[T]) Exists(ctx context.Context, id any, scopes ...Scope) (bool, error) {
	total, err := count(r.query(ctx, scopes).Where(primaryKey(id)))
	return total > 0, err
}

// Count returns the number of rows matching scopes before pagination.
func (r *Repository[T]) Count(ctx context.Context, scopes ...Scope) (int64, error) {
	return count(r.query(ctx, scopes))
}

func (r *Repository[T]) query(ctx context.Context, scopes []Scope) *gorm.DB {
	db := r.DB(ctx).Model(new(T))
	for _, scope := range scopes {
		db = scope(db)
	}
	return db
}

func count(query *gorm.DB) (int64, error) {
	counter := query.Session(&gorm.Session{}).Limit(-1).Offset(-1)
	counter.Statement.Preloads = nil
	var total int64
	err := counter.Count(&total).Error
	return total, err
}

func primaryKey(id any) clause.Expression {
	return clause.Eq{Column: clause.PrimaryColumn, Value: id}
}

func mapError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

func writeError(result *gorm.DB) error {
	if result.Error != nil {
		return mapError(result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
