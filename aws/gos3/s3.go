package gos3

import (
	"context"
	"mime/multipart"
	"strings"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go.uber.org/zap"
)

type GoS3Config struct {
	Region          string
	BaseEndpoint    string
	AccessKeyID     string
	SecretAccessKey string
	ProjectName     string
}

type gos3 struct {
	client *s3.Client
	log    *zap.Logger
	conf   GoS3Config
}

var GoS3Client *gos3

func InitGoS3(
	ctx context.Context,
	conf GoS3Config,
	log *zap.Logger,
) {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetServiceName("GoS3"),
		)
	}
	log = log.Named("GoS3")

	cnf, er := config.LoadDefaultConfig(
		ctx,
		config.WithRegion(conf.Region),
		config.WithBaseEndpoint(conf.BaseEndpoint),
	)
	if er != nil {
		log.Fatal("load aws config failed", zap.Error(er))
	}

	client := s3.NewFromConfig(cnf, func(o *s3.Options) {
		o.UsePathStyle = true
		o.Credentials = credentials.NewStaticCredentialsProvider(
			conf.AccessKeyID,
			conf.SecretAccessKey,
			"",
		)
	})

	GoS3Client = &gos3{
		client: client,
		log:    log,
		conf:   conf,
	}
	log.Info("[GoS3] Initialized successfully...")
}

func (g *gos3) Client() *s3.Client {
	return g.client
}

type GoS3UploadFileResult struct {
	ID       string
	Location string
}

func (g *gos3) UploadFile(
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
