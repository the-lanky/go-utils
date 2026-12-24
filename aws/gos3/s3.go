package gos3

import (
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go.uber.org/zap"
)

// GoS3Config configures the SDK client and bucket prefix.
type GoS3Config struct {
	Region          string `mapstructure:"region"`
	BaseEndpoint    string `mapstructure:"baseEndpoint"`
	AccessKeyID     string `mapstructure:"accessKeyID"`
	SecretAccessKey string `mapstructure:"secretAccessKey"`
	ProjectName     string `mapstructure:"projectName"`
}

// Client wraps the S3 SDK and its health bucket.
type Client struct {
	client       *s3.Client
	log          *zap.Logger
	conf         GoS3Config
	healthBucket string
	transport    *http.Transport
}

type settings struct {
	healthBucket string
	sdkOptions   []func(*s3.Options)
}

// Option customizes Open and New.
type Option func(*settings)

// WithHealthBucket sets the full bucket name Ping checks.
func WithHealthBucket(bucket string) Option {
	return func(s *settings) { s.healthBucket = bucket }
}

// WithS3Options adjusts underlying SDK options. A supplied HTTP client remains
// owned by its caller.
func WithS3Options(configure func(*s3.Options)) Option {
	return func(s *settings) { s.sdkOptions = append(s.sdkOptions, configure) }
}

// Open builds an S3 client. The AWS credential chain is used when both
// static credential fields are empty. Call Ping to check bucket access.
func Open(ctx context.Context, conf GoS3Config, log *zap.Logger, opts ...Option) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	settings := settings{healthBucket: bucketName(conf.ProjectName, "")}
	for _, opt := range opts {
		opt(&settings)
	}
	transport := awshttp.NewBuildableClient().GetTransport()
	httpClient := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || (req.Response.StatusCode != http.StatusTemporaryRedirect &&
				req.Response.StatusCode != http.StatusPermanentRedirect) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	loadOptions := []func(*config.LoadOptions) error{
		config.WithRegion(conf.Region),
		config.WithBaseEndpoint(conf.BaseEndpoint),
		config.WithHTTPClient(httpClient),
	}
	if conf.AccessKeyID != "" || conf.SecretAccessKey != "" {
		loadOptions = append(loadOptions, config.WithCredentialsProvider(staticCredentials(conf)))
	}
	cnf, err := config.LoadDefaultConfig(ctx, loadOptions...)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, fmt.Errorf("gos3: load AWS config: %w", err)
	}
	client := s3.NewFromConfig(cnf, append([]func(*s3.Options){
		func(o *s3.Options) { o.UsePathStyle = true },
	}, settings.sdkOptions...)...)

	log = baseLogger(log).Named("GoS3")
	gologger.FromContext(ctx, log).Info("s3 client initialized")
	return &Client{client: client, log: log, conf: conf, healthBucket: settings.healthBucket, transport: transport}, nil
}

// New opens a client and logs fatally on failure.
func New(ctx context.Context, conf GoS3Config, log *zap.Logger, opts ...Option) *Client {
	log = baseLogger(log)
	client, err := Open(ctx, conf, log, opts...)
	if err != nil {
		gologger.FromContext(ctx, log.Named("GoS3")).Fatal("initialize s3 client failed", zap.Error(err))
	}
	return client
}

func baseLogger(log *zap.Logger) *zap.Logger {
	if log == nil {
		return gologger.Fallback("GoS3")
	}
	return log
}

func staticCredentials(conf GoS3Config) aws.CredentialsProvider {
	return credentials.NewStaticCredentialsProvider(conf.AccessKeyID, conf.SecretAccessKey, "")
}

// GoS3Client is the client set by InitGoS3.
//
// Deprecated: use Open and keep the returned client.
var GoS3Client *Client

// InitGoS3 sets the package's default client.
//
// Deprecated: use New or Open.
func InitGoS3(ctx context.Context, conf GoS3Config, log *zap.Logger) {
	GoS3Client = New(ctx, conf, log, WithS3Options(func(o *s3.Options) {
		o.Credentials = staticCredentials(conf)
	}))
}

// Client returns the underlying S3 SDK client.
func (g *Client) Client() *s3.Client { return g.client }

// Ping uses HeadBucket to check access to the configured health bucket.
func (g *Client) Ping(ctx context.Context) error {
	if g.healthBucket == "" {
		return fmt.Errorf("gos3: configure ProjectName or WithHealthBucket for Ping")
	}
	_, err := g.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(g.healthBucket)})
	if err != nil {
		return fmt.Errorf("gos3: head bucket %q: %w", g.healthBucket, err)
	}
	return nil
}

// Close releases idle connections owned by this client.
func (g *Client) Close() error {
	g.transport.CloseIdleConnections()
	return nil
}

// GetFile opens an object for streaming. The caller closes the returned body.
func (g *Client) GetFile(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	dest := bucketName(g.conf.ProjectName, bucket)
	res, err := g.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(dest), Key: aws.String(key)})
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("get file failed", zap.String("bucket", dest), zap.String("key", key), zap.Error(err))
		return nil, err
	}
	return res.Body, nil
}

// PresignGet returns a URL for downloading an object. Expiry must be at
// least one second and at most seven days.
func (g *Client) PresignGet(ctx context.Context, bucket, key string, expiry time.Duration) (string, error) {
	if err := checkExpiry(expiry); err != nil {
		return "", err
	}
	dest := bucketName(g.conf.ProjectName, bucket)
	res, err := s3.NewPresignClient(g.client).PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(dest), Key: aws.String(key),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

type GoS3UploadFileResult struct {
	ID       string
	Location string
}

func (g *Client) UploadFile(
	ctx context.Context,
	bucket string,
	key string,
	file multipart.File,
) (*GoS3UploadFileResult, error) {
	u := manager.NewUploader(g.client)
	uploadDest := bucketName(g.conf.ProjectName, bucket)
	res, err := u.Upload(ctx, &s3.PutObjectInput{
		Bucket: aws.String(uploadDest),
		Key:    aws.String(key),
		Body:   file,
	})
	if err != nil {
		gologger.FromContext(ctx, g.log).Error("upload file failed", zap.String("bucket", uploadDest), zap.String("key", key), zap.Error(err))
		return nil, err
	}

	gologger.FromContext(ctx, g.log).Info("file uploaded", zap.String("bucket", uploadDest), zap.String("key", key))

	return &GoS3UploadFileResult{
		ID:       res.UploadID,
		Location: res.Location,
	}, nil
}

// bucketName builds the destination bucket from the project name and an
// optional bucket suffix, joined with "-" (for example "myproject-images").
// Leading "-" or "." in the suffix is dropped, so callers that already
// passed "-images" get the same result. With no project name the suffix is
// used alone.
func bucketName(projectName, bucket string) string {
	bucket = strings.TrimLeft(strings.TrimSpace(bucket), "-.")
	projectName = strings.TrimSpace(projectName)
	switch {
	case bucket == "":
		return projectName
	case projectName == "":
		return bucket
	default:
		return projectName + "-" + bucket
	}
}

func checkExpiry(expiry time.Duration) error {
	if expiry < time.Second || expiry > 7*24*time.Hour {
		return fmt.Errorf("gos3: presign expiry must be between one second and seven days")
	}
	return nil
}
