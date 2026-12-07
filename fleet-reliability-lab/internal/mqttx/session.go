// Package mqttx is a small MQTT 5 client used by fleetsim and ingest-bridge.
package mqttx

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/eclipse/paho.golang/packets"
	"github.com/eclipse/paho.golang/paho"
)

// Message is one MQTT publish.
type Message struct {
	Topic   string
	QoS     byte
	Retain  bool
	Payload []byte
	User    map[string]string
}

// Options configures a session. Addr is host:port.
type Options struct {
	Addr          string
	ClientID      string
	Username      string
	Password      string
	KeepAlive     uint16
	SessionExpiry uint32
	Will          *Message
	OnMessage     func(Message)
}

// Session is one MQTT 5 connection.
type Session struct {
	client *paho.Client
	conn   net.Conn
}

// Dial connects and sends CONNECT.
func Dial(ctx context.Context, opt Options) (*Session, error) {
	if opt.KeepAlive == 0 {
		opt.KeepAlive = 30
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", opt.Addr)
	if err != nil {
		return nil, err
	}
	safe := packets.NewThreadSafeConn(conn)
	cfg := paho.ClientConfig{Conn: safe, ClientID: opt.ClientID}
	if opt.OnMessage != nil {
		cfg.OnPublishReceived = []func(paho.PublishReceived) (bool, error){
			func(pr paho.PublishReceived) (bool, error) {
				if pr.Packet == nil {
					return true, nil
				}
				user := map[string]string{}
				if pr.Packet.Properties != nil {
					for _, u := range pr.Packet.Properties.User {
						user[u.Key] = u.Value
					}
				}
				opt.OnMessage(Message{
					Topic: pr.Packet.Topic, QoS: pr.Packet.QoS, Retain: pr.Packet.Retain,
					Payload: append([]byte(nil), pr.Packet.Payload...), User: user,
				})
				return true, nil
			},
		}
	}
	c := paho.NewClient(cfg)
	expiry := opt.SessionExpiry
	cp := &paho.Connect{
		ClientID:   opt.ClientID,
		KeepAlive:  opt.KeepAlive,
		CleanStart: true,
		Username:   opt.Username,
		Password:   []byte(opt.Password),
		Properties: &paho.ConnectProperties{SessionExpiryInterval: &expiry},
	}
	if opt.Username != "" {
		cp.UsernameFlag = true
	}
	if opt.Password != "" {
		cp.PasswordFlag = true
	}
	if opt.Will != nil {
		cp.WillMessage = &paho.WillMessage{
			Topic: opt.Will.Topic, Payload: opt.Will.Payload, QoS: opt.Will.QoS, Retain: opt.Will.Retain,
		}
		one := byte(1)
		cp.WillProperties = &paho.WillProperties{ContentType: "application/json", PayloadFormat: &one}
	}
	ca, err := c.Connect(ctx, cp)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if ca.ReasonCode != 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("mqtt connack %d", ca.ReasonCode)
	}
	return &Session{client: c, conn: conn}, nil
}

// Publish sends one message. QoS 0 returns when the bytes are written.
func (s *Session) Publish(ctx context.Context, m Message) error {
	one := byte(1)
	props := &paho.PublishProperties{ContentType: "application/json", PayloadFormat: &one}
	for k, v := range m.User {
		props.User.Add(k, v)
	}
	_, err := s.client.Publish(ctx, &paho.Publish{
		Topic: m.Topic, QoS: m.QoS, Retain: m.Retain, Payload: m.Payload, Properties: props,
	})
	return err
}

// Subscribe registers MQTT subscriptions. Incoming messages go to OnMessage.
func (s *Session) Subscribe(ctx context.Context, topics map[string]byte) error {
	subs := make([]paho.SubscribeOptions, 0, len(topics))
	for topic, qos := range topics {
		subs = append(subs, paho.SubscribeOptions{Topic: topic, QoS: qos})
	}
	sa, err := s.client.Subscribe(ctx, &paho.Subscribe{Subscriptions: subs})
	if err != nil {
		return err
	}
	if sa != nil {
		for _, code := range sa.Reasons {
			if code >= 0x80 {
				return fmt.Errorf("mqtt suback %d", code)
			}
		}
	}
	return nil
}

// Close sends DISCONNECT and closes the socket.
func (s *Session) Close() error {
	_ = s.client.Disconnect(&paho.Disconnect{ReasonCode: 0})
	return s.conn.Close()
}
