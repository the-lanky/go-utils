package goresponse

import "testing"

func TestCreateMeta(t *testing.T) {
	cases := []struct{ page, perPage, total, wantTotalPage int }{
		{1, 10, 0, 1},
		{1, 10, 10, 1},
		{1, 10, 11, 2},
		{2, 25, 100, 4},
		{1, 0, 50, 1}, // used to divide by zero
	}
	r := NewGoResponseClient()
	for _, c := range cases {
		m := r.CreateMeta(c.page, c.perPage, c.total)
		if m.TotalPage != c.wantTotalPage || m.Page != c.page || m.PerPage != c.perPage || m.Total != c.total {
			t.Errorf("CreateMeta(%d, %d, %d) = %+v, want totalPage %d", c.page, c.perPage, c.total, *m, c.wantTotalPage)
		}
	}
}

func TestMetaInt64(t *testing.T) {
	cases := []struct {
		page, perPage int
		total         int64
		wantTotalPage int
	}{
		{1, 10, 0, 1},
		{1, 10, 11, 2},
		{3, 25, 101, 5},
		{1, 0, 50, 1},
		{1, -5, 50, 1},
	}
	for _, c := range cases {
		m := Meta(c.page, c.perPage, c.total)
		if m.TotalPage != c.wantTotalPage || m.Page != c.page || m.PerPage != c.perPage || int64(m.Total) != c.total {
			t.Errorf("Meta(%d, %d, %d) = %+v, want totalPage %d", c.page, c.perPage, c.total, *m, c.wantTotalPage)
		}
	}
}

func TestCreateMetaMatchesMeta(t *testing.T) {
	r := NewGoResponseClient()
	for total := 0; total <= 30; total++ {
		got, want := *r.CreateMeta(2, 7, total), *Meta(2, 7, int64(total))
		if got != want {
			t.Fatalf("CreateMeta(2, 7, %d) = %+v, Meta = %+v", total, got, want)
		}
	}
}
