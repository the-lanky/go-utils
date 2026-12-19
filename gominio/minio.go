package gominio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.uber.org/zap"
)

// GoMinioConfig is a struct that represents the configuration for the GoMinio client.
type GoMinioConfig struct {
	Endpoint    string `mapstructure:"endpoint"`
	AccessKey   string `mapstructure:"accessKey"`
	SecretKey   string `mapstructure:"secretKey"`
	Location    string `mapstructure:"location"`
	ProjectName string `mapstructure:"projectName"`
	UseSSL      bool   `mapstructure:"useSSL"`
}

// Client is a MinIO client for a configured bucket.
type Client struct {
	client    *minio.Client
	log       *zap.Logger
	conf      GoMinioConfig
	transport *http.Transport
}

// Option customizes Open and New.
type Option func(*minio.Options)

// WithMinioOptions adjusts the underlying SDK options. A caller-supplied
// transport remains owned by the caller.
func WithMinioOptions(configure func(*minio.Options)) Option { return configure }

// Open builds a client for the configured endpoint. Use Ping to check bucket access.
func Open(ctx context.Context, conf GoMinioConfig, log *zap.Logger, opts ...Option) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	options := minio.Options{
		Creds:  credentials.NewStaticV4(conf.AccessKey, conf.SecretKey, ""),
		Secure: conf.UseSSL,
	}
	for _, opt := range opts {
		opt(&options)
	}
	var transport *http.Transport
	if options.Transport == nil {
		var err error
		transport, err = minio.DefaultTransport(options.Secure)
		if err != nil {
			return nil, fmt.Errorf("gominio: create transport: %w", err)
		}
		options.Transport = transport
	}
	raw, err := minio.New(conf.Endpoint, &options)
	if err != nil {
		return nil, fmt.Errorf("gominio: open client: %w", err)
	}
	log = baseLogger(log).Named("GoMinio")
	gologger.FromContext(ctx, log).Info("minio client initialized")
	return &Client{client: raw, log: log, conf: conf, transport: transport}, nil
}

// New opens a client and logs fatally on failure.
func New(ctx context.Context, conf GoMinioConfig, log *zap.Logger, opts ...Option) *Client {
	log = baseLogger(log)
	client, err := Open(ctx, conf, log, opts...)
	if err != nil {
		gologger.FromContext(ctx, log.Named("GoMinio")).Fatal("initialize minio client failed", zap.Error(err))
	}
	return client
}

func baseLogger(log *zap.Logger) *zap.Logger {
	if log == nil {
		return gologger.NewLogger(gologger.SetServiceName("GoMinio"))
	}
	return log
}

// GoMinioClient is the client set by InitGoMinio.
//
// Deprecated: use Open and keep the returned client.
var GoMinioClient *Client

// InitGoMinio sets the package's default client.
//
// Deprecated: use New or Open.
func InitGoMinio(config GoMinioConfig, log *zap.Logger) {
	GoMinioClient = New(context.Background(), config, log)
}

// Client returns the underlying MinIO SDK client.
func (g *Client) Client() *minio.Client { return g.client }

// Ping checks that the configured bucket exists and is accessible.
func (g *Client) Ping(ctx context.Context) error {
	exists, err := g.checkBucket(ctx, g.conf.ProjectName)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("gominio: bucket %q not found", g.conf.ProjectName)
	}
	return nil
}

// Close releases idle connections owned by this client.
func (g *Client) Close() error {
	if g.transport != nil {
		g.transport.CloseIdleConnections()
	}
	return nil
}

// UploadFileResponse is a struct that represents the response from the UploadFile function.
type UploadFileResponse struct {
	Key      string
	Location string
}

// ExtractedFileInfo is a struct that represents the extracted file info.
type ExtractedFileInfo struct {
	ID       string
	Filename string
	Ext      string
	MimeType string
	Size     int64
	Buffer   []byte
}

// UploadFile is a function that uploads a file to Minio.
func (g *Client) UploadFile(
	ctx context.Context,
	location string,
	key string,
	fileBuffer []byte,
	fileSize int64,
	contentType string,
) (*UploadFileResponse, error) {
	bucket := g.conf.ProjectName
	exists, err := g.checkBucket(ctx, bucket)
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("check bucket failed", zap.String("bucket", bucket), zap.Error(err))
		return nil, err
	}
	if !exists {
		gologger.FromContext(ctx, g.log).Error("bucket not found", zap.String("bucket", bucket))
		return nil, errors.New("bucket not found")
	}
	dest := fmt.Sprintf("%s/%s", location, key)
	info, err := g.client.PutObject(
		ctx,
		bucket,
		dest,
		bytes.NewReader(fileBuffer),
		fileSize,
		minio.PutObjectOptions{
			ContentType: contentType,
		},
	)
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("upload file failed", zap.String("bucket", bucket), zap.String("object", dest), zap.Error(err))
		return nil, err
	}
	gologger.FromContext(ctx, g.log).Info("file uploaded", zap.String("bucket", info.Bucket), zap.String("object", info.Key), zap.Int64("size", info.Size), zap.String("etag", info.ETag))
	info.Location = fmt.Sprintf("/%s/%s", g.conf.ProjectName, dest)
	return &UploadFileResponse{
		Key:      info.Key,
		Location: info.Location,
	}, nil
}

// GetObject streams the object at location/key from the ProjectName bucket.
// Unlike GetFile it writes nothing to disk. It checks the object exists
// before returning, so a missing object is an error here, not on first read.
// The caller must close the returned reader.
func (g *Client) GetObject(ctx context.Context, location, key string) (io.ReadCloser, error) {
	bucket := g.conf.ProjectName
	dest := fmt.Sprintf("%s/%s", location, key)
	obj, err := g.client.GetObject(ctx, bucket, dest, minio.GetObjectOptions{})
	if err == nil {
		_, err = obj.Stat()
		if err != nil {
			obj.Close()
		}
	}
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("get object failed", zap.String("bucket", bucket), zap.String("object", dest), zap.Error(err))
		return nil, err
	}
	return obj, nil
}

// GetFile is a function that gets a file from Minio.
// It downloads the object into a temporary file and returns it opened and
// positioned at the start. The caller must close the file and may remove it
// with os.Remove(file.Name()).
// Any failure, including a missing object, is returned as an error.
func (g *Client) GetFile(
	ctx context.Context,
	location string,
	key string,
) (*os.File, error) {
	bucket := g.conf.ProjectName
	dest := fmt.Sprintf("%s/%s", location, key)
	obj, err := g.client.GetObject(ctx, bucket, dest, minio.GetObjectOptions{})
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("get file failed", zap.String("bucket", bucket), zap.String("object", dest), zap.Error(err))
		return nil, err
	}
	defer obj.Close()

	var buff bytes.Buffer
	_, err = buff.ReadFrom(obj)
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("read file failed", zap.Error(err))
		return nil, err
	}

	// The random part goes first so the extension is kept, and only the
	// base name is used because CreateTemp rejects path separators.
	var file *os.File
	file, err = os.CreateTemp("", "*-"+filepath.Base(key))
	if err != nil {
		return nil, err
	}
	_, err = file.Write(buff.Bytes())
	if err != nil {
		file.Close()
		return nil, err
	}

	// Reset file pointer to the beginning for reading
	_, err = file.Seek(0, io.SeekStart)
	if err != nil {
		file.Close()
		return nil, err
	}

	return file, nil
}

// ExtractFileInfo is a function that extracts the file info from a file.
func (g *Client) ExtractFileInfo(f *os.File) (*ExtractedFileInfo, error) {
	if f == nil {
		return nil, errors.New("file is nil")
	}
	file, err := f.Stat()
	if err != nil {
		g.log.Error("get file info failed", zap.Error(err))
		return nil, err
	}
	size := file.Size()
	buffer := make([]byte, size)
	// Read the whole file from the start, whatever the current offset is.
	_, err = io.ReadFull(io.NewSectionReader(f, 0, size), buffer)
	if err != nil {
		g.log.Error("read file failed", zap.Error(err))
		return nil, err
	}
	fn := f.Name()
	ext := filepath.Ext(fn)
	ct := http.DetectContentType(buffer)
	return &ExtractedFileInfo{
		ID:       uuid.New().String(),
		Filename: fn,
		Ext:      ext,
		MimeType: ct,
		Size:     size,
		Buffer:   buffer,
	}, nil
}

// MExtractFileInfo is a function that extracts the file info from a multipart file.
func (g *Client) MExtractFileInfo(f *multipart.FileHeader) (*ExtractedFileInfo, error) {
	fn := f.Filename
	fs := f.Size
	ext := filepath.Ext(fn)
	ct := f.Header.Get("Content-Type")
	buffer := make([]byte, fs)
	file, err := f.Open()
	if err != nil {
		g.log.Error("open file failed", zap.String("file", fn), zap.Error(err))
		return nil, err
	}
	defer file.Close()
	_, err = io.ReadFull(file, buffer)
	if err != nil {
		g.log.Error("read file failed", zap.Error(err))
		return nil, err
	}
	return &ExtractedFileInfo{
		ID:       uuid.New().String(),
		Filename: fn,
		Ext:      ext,
		MimeType: ct,
		Size:     fs,
		Buffer:   buffer,
	}, nil
}

// checkBucket is a function that checks if a bucket exists.
func (g *Client) checkBucket(
	ctx context.Context,
	bucketName string,
) (bool, error) {
	exists, err := g.client.BucketExists(ctx, bucketName)
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("check bucket failed", zap.String("bucket", bucketName), zap.Error(err))
		return false, err
	}
	return exists, nil
}
