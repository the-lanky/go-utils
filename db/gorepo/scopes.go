package gorepo

import (
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Scope adds conditions to a GORM query.
type Scope = func(*gorm.DB) *gorm.DB

// Where adds a GORM condition. Use placeholders for user input.
func Where(query any, args ...any) Scope {
	return func(db *gorm.DB) *gorm.DB { return db.Where(query, args...) }
}

// Preload loads an association with optional GORM conditions.
func Preload(association string, args ...any) Scope {
	return func(db *gorm.DB) *gorm.DB { return db.Preload(association, args...) }
}

// OrderBy maps allowed request field names to database column names. Unknown
// fields are ignored and mapped names are quoted as SQL identifiers.
func OrderBy(fields []gorequest.SortField, allowed map[string]string) Scope {
	columns := make([]clause.OrderByColumn, 0, len(fields))
	for _, field := range fields {
		if column := allowed[field.Field]; column != "" {
			columns = append(columns, clause.OrderByColumn{
				Column: clause.Column{Table: clause.CurrentTable, Name: column},
				Desc:   field.Desc,
			})
		}
	}
	return func(db *gorm.DB) *gorm.DB {
		if len(columns) == 0 {
			return db
		}
		return db.Clauses(clause.OrderBy{Columns: columns})
	}
}
