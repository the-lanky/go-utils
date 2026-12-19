package gorabbit

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/google/uuid"
	"github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

// ConsumerFunc is a type that represents the consumer function.
// Messages are auto-acknowledged when delivered, so a message whose
// consumer returns an error or panics is logged and not redelivered.
type ConsumerFunc func(msg amqp091.Delivery) error

// GoRabbitConsumer is a struct that represents the consumer.
// It is used to represent the consumer.
type GoRabbitConsumer struct {
	Consume ConsumerFunc
}

// GoRabbitPublisherOption is a struct that represents the publisher option.
// It is used to represent the publisher option.
type GoRabbitPublisherOption struct {
	Topic      string
	Message    any
	UserId     string
	AppId      string
	Retries    int
	RetryDelay int
}

// Publisher is an interface that defines the methods for the publisher.
// It is used to define the methods for the publisher.
type Publisher interface {
	Publish(ctx context.Context, opt GoRabbitPublisherOption) error
}

// GoRabbitConsumerMessages is a type that represents the consumer messages.
// It is used to represent the consumer messages.
type GoRabbitConsumerMessages map[string]map[string]GoRabbitConsumer

// GoRabbit is the interface returned by the legacy New constructor.
//
// Deprecated: use Client with Open.
type GoRabbit interface {
	Publisher() Publisher
	Listen(consumers GoRabbitConsumerMessages)
	Close()
}

// Client owns a RabbitMQ connection and its publishing channel.
type Client struct {
	acn                   *amqp091.Connection
	ach                   *amqp091.Channel
	log                   *zap.Logger
	withMessageEncryption bool
	cr                    *crypto
	conf                  GoRabbitConfiguration
	settings              settings
	lifetime              context.Context
	cancel                context.CancelFunc
	closeOnce             sync.Once
	closeErr              error
}

// Publish is a function that publishes the message.
// It takes a context and a GoRabbitPublisherOption and returns an error.
// This is used to publish the message.
func (r *Client) Publish(
	ctx context.Context,
	opt GoRabbitPublisherOption,
) error {
	log := gologger.FromContext(ctx, r.log)
	log.Info("publishing message", zap.String("topic", opt.Topic))

	if strings.TrimSpace(opt.Topic) == "" {
		return errors.New("topic is required")
	}

	if opt.Message == nil {
		return errors.New("message is required")
	}

	attempts, interval := max(opt.Retries, 1), 2*time.Second
	if opt.RetryDelay > 0 {
		interval = time.Duration(opt.RetryDelay) * time.Millisecond
	}
	uid := uuid.New().String()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		log.Info("publishing topic", zap.Int("attempt", attempt), zap.String("messageId", uid), zap.String("topic", opt.Topic))
		if r.conf.Debug {
			log.Debug("message payload", zap.String("messageId", uid), zap.Any("message", opt.Message))
		}

		var msg []byte
		if r.withMessageEncryption {
			msg, err = r.cr.encrypt(opt.Message)
		} else {
			msg, err = r.cr.toBytes(opt.Message)
		}
		if err == nil {
			err = r.ach.PublishWithContext(ctx, r.settings.exchange, opt.Topic, false, false, amqp091.Publishing{
				ContentType: "text/plain", MessageId: uid, Body: msg,
			})
		}
		if err == nil {
			log.Info("message published", zap.String("messageId", uid))
			return nil
		}
		log.Error("publish message failed", zap.Int("attempt", attempt), zap.String("messageId", uid), zap.Error(err))
		if attempt < attempts {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return err
}

// handleDelivery runs the consumer registered for one message.
// A panic in the consumer is recovered and logged with its stack; the
// message is lost (deliveries are auto-acked) and the next one is handled.
func (r *Client) handleDelivery(
	ctx context.Context,
	consumers GoRabbitConsumerMessages,
	queue string,
	msg amqp091.Delivery,
) {
	messageId := msg.MessageId
	topic := msg.RoutingKey
	log := gologger.FromContext(ctx, r.log).With(zap.String("messageId", messageId), zap.String("topic", topic))

	defer func() {
		if rc := recover(); rc != nil {
			log.Error("consumer panic",
				zap.Any("panic", rc),
				zap.ByteString("stack", debug.Stack()),
			)
		}
	}()

	log.Info("consuming message")

	consumer, ok := consumers[queue][topic]
	if !ok {
		log.Error("consumer not found")
		return
	}

	if r.withMessageEncryption {
		decrypted, err := r.cr.decrypt(string(msg.Body))
		if err != nil {
			log.Error("decrypt message failed", zap.Error(err))
			return
		}
		msg.Body = decrypted
	}

	if r.conf.Debug {
		log.Info("message payload", zap.ByteString("body", msg.Body))
	}

	if err := consumer.Consume(msg); err != nil {
		log.Error("consume message failed", zap.Error(err))
	}
}

// Publisher is a function that returns the publisher.
// It takes nothing and returns a Publisher.
// This is used to return the publisher.
func (r *Client) Publisher() Publisher {
	return r
}

// GoRabbitConfiguration is a struct that represents the configuration for the GoRabbit.
// It is used to represent the configuration for the GoRabbit.
type GoRabbitConfiguration struct {
	Host     string `mapstructure:"host"`
	Port     string `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	Secret   string `mapstructure:"secret"`
	Debug    bool   `mapstructure:"debug"`
}

// crypto is a struct that represents the crypto.
// It is used to represent the crypto.
type crypto struct {
	secret string
}

// toBytes is a function that converts the data to bytes.
// It takes a any and returns a []byte and an error.
// This is used to convert the data to bytes.
func (c *crypto) toBytes(data any) ([]byte, error) {
	return json.Marshal(data)
}

// encode is a function that encodes the data to base64.
// It takes a []byte and returns a string.
// This is used to encode the data to base64.
func (c *crypto) encode(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// decode is a function that decodes the data from base64.
// It takes a string and returns a []byte and an error.
// This is used to decode the data from base64.
func (c *crypto) decode(data string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(data)
}

// getBlock is a function that returns the block.
// It takes nothing and returns a cipher.Block and an error.
// This is used to return the block.
func (c *crypto) getBlock() (cipher.Block, error) {
	return aes.NewCipher([]byte(c.secret))
}

// encrypt is a function that encrypts the message.
// It takes a any and returns a []byte and an error.
// This is used to encrypt the message.
func (c *crypto) encrypt(message any) ([]byte, error) {
	plaintext, err := c.toBytes(message)
	if err != nil {
		return nil, err
	}

	blk, err := c.getBlock()
	if err != nil {
		return nil, err
	}

	iv := make([]byte, ivSize)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}

	cfb := cipher.NewCFBEncrypter(blk, iv)
	ciphertext := make([]byte, len(plaintext))
	cfb.XORKeyStream(ciphertext, plaintext)

	// Prepend IV to ciphertext so decrypt can extract it
	encrypted := append(iv, ciphertext...)
	return []byte(c.encode(encrypted)), nil
}

// decrypt is a function that decrypts the message.
// It takes a string and returns a []byte and an error.
// This is used to decrypt the message.
func (c *crypto) decrypt(message string) ([]byte, error) {
	ciphertext, err := c.decode(message)
	if err != nil {
		return nil, err
	}

	if len(ciphertext) < ivSize {
		return nil, errors.New("ciphertext too short")
	}

	iv := ciphertext[:ivSize]
	ciphertext = ciphertext[ivSize:]

	blk, err := c.getBlock()
	if err != nil {
		return nil, err
	}

	cfb := cipher.NewCFBDecrypter(blk, iv)
	plaintext := make([]byte, len(ciphertext))
	cfb.XORKeyStream(plaintext, ciphertext)

	return plaintext, nil
}

const ivSize = 16

// validateKey checks that the secret can be used as an AES key.
// AES accepts only keys of exactly 16, 24 or 32 bytes (AES-128/192/256).
func validateKey(secret string) error {
	switch len(secret) {
	case 16, 24, 32:
		return nil
	default:
		return fmt.Errorf("secret must be exactly 16, 24 or 32 bytes long, got %d", len(secret))
	}
}

// initCrypto is a function that initializes the crypto.
// It takes a string and returns a *crypto.
// The secret may be empty when message encryption is disabled;
// in that case only toBytes is used.
func initCrypto(secret string) *crypto {
	return &crypto{secret: secret}
}
