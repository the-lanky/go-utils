package gominio_test

import (
	"context"
	"io"
	"mime/multipart"
	"os"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gominio"
)

func Example() {
	ctx := context.Background()
	var app *goapp.App // goapp.New(...)

	client, err := gominio.Open(ctx, gominio.GoMinioConfig{
		Endpoint: "localhost:9000", AccessKey: "minio", SecretKey: "minio123",
		ProjectName: "myproject", // the bucket; it must already exist
	}, app.Logger())
	if err != nil {
		panic(err)
	}
	app.Register("minio", client)

	var file *multipart.FileHeader // from c.FormFile("avatar")
	info, err := client.MExtractFileInfo(file)
	if err != nil {
		panic(err)
	}
	// Stored as myproject/avatars/<id><ext>.
	_, _ = client.UploadFile(ctx, "avatars", info.ID+info.Ext, info.Buffer, info.Size, info.MimeType)

	body, err := client.GetObject(ctx, "avatars", info.ID+info.Ext) // a stream
	if err == nil {
		defer body.Close()
		_, _ = io.Copy(io.Discard, body)
	}

	f, err := client.GetFile(ctx, "avatars", info.ID+info.Ext) // a temp file
	if err == nil {
		defer os.Remove(f.Name())
		defer f.Close()
	}
}
