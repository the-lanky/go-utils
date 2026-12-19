package gos3_test

import (
	"context"
	"io"
	"mime/multipart"
	"time"

	"github.com/the-lanky/go-utils/v3/aws/gos3"
	"github.com/the-lanky/go-utils/v3/goapp"
)

func Example() {
	ctx := context.Background()
	var app *goapp.App // goapp.New(...)

	client, err := gos3.Open(ctx, gos3.GoS3Config{
		Region: "ap-southeast-1", ProjectName: "myproject",
		// BaseEndpoint: "http://localhost:4566", // LocalStack or MinIO
	}, app.Logger(), gos3.WithHealthBucket("myproject-images"))
	if err != nil {
		panic(err)
	}
	app.Register("s3", client)

	var file multipart.File                                // from fileHeader.Open()
	_, _ = client.UploadFile(ctx, "images", "a.png", file) // bucket myproject-images

	body, err := client.GetFile(ctx, "images", "a.png")
	if err == nil {
		defer body.Close()
		_, _ = io.Copy(io.Discard, body)
	}

	url, err := client.PresignGet(ctx, "images", "a.png", 15*time.Minute)
	_, _ = url, err
}
