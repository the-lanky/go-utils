package gos3

import "testing"

func TestBucketName(t *testing.T) {
	cases := []struct{ project, bucket, want string }{
		{"myproject", "", "myproject"},
		{"myproject", "images", "myproject-images"},
		{"myproject", "-images", "myproject-images"},
		{"myproject", ".images", "myproject-images"},
		{"", "images", "images"},
		{" myproject ", " images ", "myproject-images"},
	}
	for _, c := range cases {
		if got := bucketName(c.project, c.bucket); got != c.want {
			t.Errorf("bucketName(%q, %q) = %q, want %q", c.project, c.bucket, got, c.want)
		}
	}
}
