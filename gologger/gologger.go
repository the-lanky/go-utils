package gologger

import (
	"fmt"
	"os"

	"github.com/mattn/go-colorable"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

const (
	defaultLogDir = "logs"
	logsFileName  = "app"
	timeLayout    = "2006-01-02 15:04:05"
)

// Logger is the global logger set by New.
// Packages in this module never replace it: when they are given a nil
// logger they build their own with NewLogger.
var Logger *zap.Logger

// stdout is where console output goes. Tests replace it.
var stdout = func() zapcore.WriteSyncer {
	return zapcore.Lock(zapcore.AddSync(colorable.NewColorableStdout()))
}

// config represents the configuration for the logger.
type config struct {
	isProduction bool
	serviceName  string
	fields       map[string]any
	fileOutput   bool
	logDir       string
}

// Option configures the logger built by New or NewLogger.
type Option func(*config)

// SetIsProduction sets production mode: Info level instead of Debug, and
// JSON instead of coloured text on stdout.
func SetIsProduction(isProduction bool) Option {
	return func(c *config) {
		c.isProduction = isProduction
	}
}

// SetServiceName sets the serviceName field.
func SetServiceName(serviceName string) Option {
	return func(c *config) {
		c.serviceName = serviceName
	}
}

// SetFields sets extra fields written with every entry.
func SetFields(fields map[string]any) Option {
	return func(c *config) {
		c.fields = fields
	}
}

// SetFileOutput turns the log file on or off. It is on by default; turn it
// off in containers that collect stdout.
func SetFileOutput(on bool) Option {
	return func(c *config) {
		c.fileOutput = on
	}
}

// SetLogDir sets the directory for log files. Default: "logs", relative to
// the working directory.
func SetLogDir(dir string) Option {
	return func(c *config) {
		c.logDir = dir
	}
}

// New builds a logger, stores it in the global Logger and returns it.
func New(opts ...Option) *zap.Logger {
	Logger = NewLogger(opts...)
	return Logger
}

// NewLogger builds and returns a logger without touching the global Logger.
//
// Development: coloured text on stdout. Production: JSON on stdout.
// With file output on (the default), JSON lines also go to
// <dir>/app-YYYY-MM-DD.log, a new file each day.
// The serviceName, isProduction and SetFields fields go to every JSON
// output; the coloured console leaves them out. Call Sync before exit.
func NewLogger(opts ...Option) *zap.Logger {
	cnf := &config{
		serviceName: "app",
		fields:      make(map[string]any),
		fileOutput:  true,
		logDir:      defaultLogDir,
	}
	for _, opt := range opts {
		opt(cnf)
	}

	level := zap.NewAtomicLevelAt(zapcore.DebugLevel)
	if cnf.isProduction {
		level.SetLevel(zapcore.InfoLevel)
	}

	serviceFields := make([]zap.Field, 0, len(cnf.fields)+2)
	for k, v := range cnf.fields {
		serviceFields = append(serviceFields, zap.Any(k, v))
	}
	if len(cnf.serviceName) > 0 {
		serviceFields = append(serviceFields, zap.String("serviceName", cnf.serviceName))
	}
	serviceFields = append(serviceFields, zap.Bool("isProduction", cnf.isProduction))

	var console zapcore.Core
	if cnf.isProduction {
		console = zapcore.NewCore(zapcore.NewJSONEncoder(jsonEncoderConfig()), stdout(), level).With(serviceFields)
	} else {
		console = zapcore.NewCore(zapcore.NewConsoleEncoder(consoleEncoderConfig()), stdout(), level)
	}

	cores := []zapcore.Core{console}
	if cnf.fileOutput {
		if err := os.MkdirAll(cnf.logDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "gologger: no log file, cannot create %s: %v\n", cnf.logDir, err)
		} else {
			cores = append(cores, zapcore.NewCore(
				zapcore.NewJSONEncoder(jsonEncoderConfig()),
				sharedLogFile(cnf.logDir),
				level,
			).With(serviceFields))
		}
	}

	return zap.New(
		zapcore.NewTee(cores...),
		zap.AddCaller(),
		zap.AddStacktrace(zapcore.ErrorLevel),
	)
}

func jsonEncoderConfig() zapcore.EncoderConfig {
	return zapcore.EncoderConfig{
		TimeKey:        "@time",
		LevelKey:       "@level",
		MessageKey:     "@message",
		NameKey:        "component",
		CallerKey:      "caller",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.TimeEncoderOfLayout(timeLayout),
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
		EncodeName:     zapcore.FullNameEncoder,
	}
}

func consoleEncoderConfig() zapcore.EncoderConfig {
	c := jsonEncoderConfig()
	c.EncodeLevel = zapcore.CapitalColorLevelEncoder
	return c
}
