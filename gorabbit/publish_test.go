package gorabbit

import (
	"net/url"
	"os"
	"testing"

	"github.com/rabbitmq/amqp091-go"
)

func TestPublishingProperties(t *testing.T) {
	tests := []struct {
		name      string
		client    *Client
		opt       GoRabbitPublisherOption
		wantType  string
		wantAppID string
	}{
		{"plain body is JSON", &Client{}, GoRabbitPublisherOption{}, "application/json", ""},
		{"encrypted body is text", &Client{withMessageEncryption: true}, GoRabbitPublisherOption{}, "text/plain", ""},
		{"default app id", &Client{settings: settings{appID: "orders"}}, GoRabbitPublisherOption{}, "application/json", "orders"},
		{"message app id wins", &Client{settings: settings{appID: "orders"}}, GoRabbitPublisherOption{AppId: "billing"}, "application/json", "billing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.opt.UserId = "svc"
			p := tt.client.publishing(tt.opt, "id-1", []byte("{}"))
			if p.ContentType != tt.wantType || p.AppId != tt.wantAppID || p.UserId != "svc" ||
				p.MessageId != "id-1" || string(p.Body) != "{}" {
				t.Fatalf("got %+v", p)
			}
		})
	}
}

func TestPublishPropertiesIntegration(t *testing.T) {
	rt := newRabbitTest(t, WithAppID("orders"))
	u, err := url.Parse(os.Getenv("GORABBIT_TEST_URL"))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan amqp091.Delivery, 1)
	stop := rt.consume(Queue{Name: rt.queue, Topics: map[string]ConsumerFunc{
		"props.test": func(m amqp091.Delivery) error { got <- m; return nil },
	}})
	defer stop()
	user := u.User.Username()
	if err := rt.client.Publish(rt.ctx, GoRabbitPublisherOption{Topic: "props.test", Message: map[string]int{"n": 1}, UserId: user}); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if m.ContentType != "application/json" || m.AppId != "orders" || m.UserId != user {
			t.Fatalf("content type %q, app id %q, user id %q", m.ContentType, m.AppId, m.UserId)
		}
	case <-rt.ctx.Done():
		t.Fatal("message not delivered")
	}
}
