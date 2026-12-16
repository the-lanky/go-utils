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
