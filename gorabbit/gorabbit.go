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

// GoRabbit is an interface that defines the methods for the GoRabbit.
// It is used to define the methods for the GoRabbit.
type GoRabbit interface {
	Publisher() Publisher
	Listen(consumers GoRabbitConsumerMessages)
	Close()
}

// rbt is a struct that represents the rabbitmq.
// It is used to represent the rabbitmq.
type rbt struct {
	acn                   *amqp091.Connection
	ach                   *amqp091.Channel
	log                   *zap.Logger
	withMessageEncryption bool
	cr                    *crypto
	conf                  GoRabbitConfiguration
}

// Publish is a function that publishes the message.
// It takes a context and a GoRabbitPublisherOption and returns an error.
// This is used to publish the message.
func (r *rbt) Publish(
	ctx context.Context,
	opt GoRabbitPublisherOption,
) error {
	log := gologger.FromContext(ctx, r.log)
	log.Info("publishing message", zap.String("topic", opt.Topic))

	if r.trimSpace(opt.Topic) == "" {
		return errors.New("topic is required")
	}

	if opt.Message == nil {
		return errors.New("message is required")
	}

	var (
		sb         = 1
		sbInterval = 2000 * time.Millisecond
		idxProcess = 0
		success    = false
		uid        = uuid.New().String()

		mut sync.Mutex
		err error
	)

	if opt.Retries > 0 {
		sb = opt.Retries
	}

	if opt.RetryDelay > 0 {
		sbInterval = time.Duration(opt.RetryDelay) * time.Millisecond
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	for ok := true; ok; ok = idxProcess < sb && !success {
		mut.Lock()

		log.Info("publishing topic",
			zap.Int("attempt", idxProcess),
			zap.String("messageId", uid),
			zap.String("topic", opt.Topic),
		)
		if r.conf.Debug {
			log.Debug("message payload", zap.String("messageId", uid), zap.Any("message", opt.Message))
		}

		var (
			msg  []byte
			err2 error
		)

		if r.withMessageEncryption {
			msg, err2 = r.cr.encrypt(opt.Message)
			if err2 != nil {
				log.Error("encrypt message failed",
					zap.Int("attempt", idxProcess),
					zap.String("messageId", uid),
					zap.Error(err2),
				)
				idxProcess++
				err = err2
				mut.Unlock()
				time.Sleep(sbInterval)
				continue
			}
		} else {
			msg, err2 = r.cr.toBytes(opt.Message)
			if err2 != nil {
				log.Error("encode message failed",
					zap.Int("attempt", idxProcess),
					zap.String("messageId", uid),
					zap.Error(err2),
				)
				idxProcess++
				err = err2
				mut.Unlock()
				time.Sleep(sbInterval)
				continue
			}
		}

		err2 = r.ach.PublishWithContext(
			ctx,
			"exchange",
			opt.Topic,
			false,
			false,
			amqp091.Publishing{
				ContentType: "text/plain",
				MessageId:   uid,
				Body:        msg,
			},
		)
		if err2 != nil {
			log.Error("publish message failed",
				zap.Int("attempt", idxProcess),
				zap.String("messageId", uid),
				zap.Error(err2),
			)
			idxProcess++
			err = err2
			mut.Unlock()
			time.Sleep(sbInterval)
			continue
		}

		success = true
		mut.Unlock()
	}

	if err != nil && !success {
		log.Error("publish message gave up",
			zap.String("messageId", uid),
			zap.Int("attempts", idxProcess),
			zap.Int("maxAttempts", sb),
		)
		return err
	}

	log.Info("message published", zap.String("messageId", uid))

	return nil
}

// Listen is a function that listens to the messages.
// It takes a GoRabbitConsumerMessages and returns nothing.
// This is used to listen to the messages.
func (r *rbt) Listen(consumers GoRabbitConsumerMessages) {
	exc := "exchange"

	if err := r.ach.ExchangeDeclare(
		exc,
		"topic",
		true,
		false,
		false,
		false,
		nil,
	); err != nil {
		r.log.Fatal("declare exchange failed", zap.String("exchange", exc), zap.Error(err))
	}

	for queue := range consumers {
		q, err := r.ach.QueueDeclare(
			queue,
			true,
			false,
			false,
			false,
			nil,
		)
		if err != nil {
			r.log.Fatal("declare queue failed", zap.String("queue", queue), zap.Error(err))
		} else {
			r.log.Info("queue declared", zap.String("queue", q.Name))
		}

		topics := consumers[queue]
		for topic := range topics {
			if err := r.ach.QueueBind(
				q.Name,
				topic,
				"exchange",
				false,
				nil,
			); err != nil {
				r.log.Fatal("bind queue failed",
					zap.String("queue", q.Name),
					zap.String("topic", topic),
					zap.Error(err),
				)
			} else {
				r.log.Info("queue bound",
					zap.String("queue", q.Name),
					zap.String("topic", topic),
				)
			}
		}

		messages, err := r.ach.Consume(
			q.Name,
			"",
			true,
			false,
			false,
			false,
			nil,
		)
		if err != nil {
			r.log.Fatal("consume queue failed", zap.String("queue", q.Name), zap.Error(err))
		}

		go r.consumeMessages(consumers, queue, messages)

		r.log.Info("queue started", zap.String("queue", queue))
	}
}

// consumeMessages is a function that consumes the messages.
// It takes a GoRabbitConsumerMessages, a string, and a channel of amqp091.Delivery and returns nothing.
// Each message is handled by handleDelivery, which recovers from panics,
// so one bad message never stops the queue or touches other queues.
// The loop ends only when the broker closes the delivery channel.
func (r *rbt) consumeMessages(
	consumers GoRabbitConsumerMessages,
	queue string,
	msgs <-chan amqp091.Delivery,
) {
	for msg := range msgs {
		r.handleDelivery(consumers, queue, msg)
	}
	r.log.Error("delivery channel closed, consumer stopped", zap.String("queue", queue))
}

// handleDelivery runs the consumer registered for one message.
// A panic in the consumer is recovered and logged with its stack; the
// message is lost (deliveries are auto-acked) and the next one is handled.
func (r *rbt) handleDelivery(
	consumers GoRabbitConsumerMessages,
	queue string,
	msg amqp091.Delivery,
) {
	messageId := msg.MessageId
	topic := msg.RoutingKey
	log := r.log.With(zap.String("messageId", messageId), zap.String("topic", topic))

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

// Close is a function that closes the rabbitmq.
// It takes nothing and returns nothing.
// This is used to close the rabbitmq.
func (r *rbt) Close() {
	if r.ach != nil {
		if err := r.ach.Close(); err != nil {
			r.log.Error("close channel failed", zap.Error(err))
		} else {
			r.log.Info("channel closed")
		}
	}

	if r.acn != nil {
		if err := r.acn.Close(); err != nil {
			r.log.Error("close connection failed", zap.Error(err))
		} else {
			r.log.Info("connection closed")
		}
	}
}

// trimSpace is a function that trims the space from the string.
// It takes a string and returns a string.
// This is used to trim the space from the string.
func (r *rbt) trimSpace(s string) string {
	return strings.TrimSpace(s)
}

// Publisher is a function that returns the publisher.
// It takes nothing and returns a Publisher.
// This is used to return the publisher.
func (r *rbt) Publisher() Publisher {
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

// New is a function that creates a new GoRabbit.
// It takes a GoRabbitConfiguration and a *zap.Logger and returns a GoRabbit.
// This is used to create a new GoRabbit.
func New(
	opt GoRabbitConfiguration,
	log *zap.Logger,
) GoRabbit {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetServiceName("GoRabbit"),
		)
	}
	log = log.Named("GoRabbit")

	withMessageEncryption := len(opt.Secret) > 0
	if withMessageEncryption {
		if err := validateKey(opt.Secret); err != nil {
			log.Fatal("invalid secret", zap.Error(err))
		}
	}

	dsn := fmt.Sprintf(
		"amqp://%s:%s@%s:%s/",
		opt.User,
		opt.Password,
		opt.Host,
		opt.Port,
	)

	conn, err := amqp091.Dial(dsn)
	if err != nil {
		log.Fatal("connect to rabbitmq failed", zap.Error(err))
	}

	ch, err := conn.Channel()
	if err != nil {
		log.Fatal("open channel failed", zap.Error(err))
	}

	return &rbt{
		acn:                   conn,
		ach:                   ch,
		log:                   log,
		withMessageEncryption: withMessageEncryption,
		cr:                    initCrypto(opt.Secret),
		conf:                  opt,
	}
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
