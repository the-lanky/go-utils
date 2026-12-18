package gorequest

import (
	"math"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// PageQuery contains the page number, size, row offset and requested sort order.
type PageQuery struct {
	Page    int
	PerPage int
	Offset  int
	Sort    []SortField
}

// SortField is a requested sort key and direction. Allowlist fields before
// using them to build database queries.
type SortField struct {
	Field string
	Desc  bool
}

type pageOptions struct {
	defaultPerPage int
	maxPerPage     int
	allowedSort    map[string]struct{}
}

// Option configures Page.
type Option func(*pageOptions)

// WithDefaultPerPage changes the page size used for missing or invalid input.
// A nonpositive size is ignored.
func WithDefaultPerPage(size int) Option {
	return func(opts *pageOptions) {
		if size > 0 {
			opts.defaultPerPage = size
		}
	}
}

// WithMaxPerPage changes the page size cap. Zero disables the cap, and a
// negative size is ignored.
func WithMaxPerPage(size int) Option {
	return func(opts *pageOptions) {
		if size >= 0 {
			opts.maxPerPage = size
		}
	}
}

// WithAllowedSort keeps only the listed case-sensitive sort fields.
// An empty list disables sorting.
func WithAllowedSort(fields ...string) Option {
	allowed := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		allowed[field] = struct{}{}
	}
	return func(opts *pageOptions) {
		opts.allowedSort = allowed
	}
}

// Page parses page, perPage and sort. Pages start at one. The default size is
// 10 and the default cap is 100. An offset beyond the int range is capped at
// math.MaxInt.
func Page(c fiber.Ctx, options ...Option) PageQuery {
	opts := pageOptions{defaultPerPage: 10, maxPerPage: 100}
	for _, option := range options {
		option(&opts)
	}

	page := positiveInt(c.Query("page"), 1)
	perPage := positiveInt(c.Query("perPage"), opts.defaultPerPage)
	if opts.maxPerPage > 0 {
		perPage = min(perPage, opts.maxPerPage)
	}
	offset := math.MaxInt
	if page-1 <= math.MaxInt/perPage {
		offset = (page - 1) * perPage
	}
	return PageQuery{Page: page, PerPage: perPage, Offset: offset, Sort: parseSort(c.Query("sort"), opts.allowedSort)}
}

func positiveInt(raw string, fallback int) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func parseSort(raw string, allowed map[string]struct{}) []SortField {
	var fields []SortField
	for part := range strings.SplitSeq(raw, ",") {
		field, desc := strings.CutPrefix(strings.TrimSpace(part), "-")
		if field == "" {
			continue
		}
		if _, ok := allowed[field]; allowed != nil && !ok {
			continue
		}
		fields = append(fields, SortField{Field: strings.Clone(field), Desc: desc})
	}
	return fields
}
