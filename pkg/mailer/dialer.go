package mailer

import (
	"crypto/tls"
	"net"
	"sync"
	"time"

	"github.com/raystack/frontier/pkg/mailer/mocks"
	"github.com/stretchr/testify/mock"

	"gopkg.in/mail.v2"
)

const (
	defaultFromHeader = "frontier@raystack.org"
)

type Dialer interface {
	DialAndSend(m *mail.Message) error
	FromHeader() string
}

func NewMockDialer() *mocks.Dialer {
	d := &mocks.Dialer{}
	d.EXPECT().DialAndSend(mock.Anything).Return(nil)
	d.EXPECT().FromHeader().Return(defaultFromHeader)
	return d
}

type DialerImpl struct {
	dialer  *mail.Dialer
	headers map[string]string
}

var greetingDeadlineOnce sync.Once

func installGreetingDeadline() {
	greetingDeadlineOnce.Do(func() {
		dial := mail.NetDialTimeout
		mail.NetDialTimeout = func(network, addr string, timeout time.Duration) (net.Conn, error) {
			conn, err := dial(network, addr, timeout)
			if err != nil || conn == nil || timeout <= 0 {
				return conn, err
			}
			if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		}
	})
}

func NewDialerImpl(SMTPHost string, SMTPPort int, SMTPUser string, SMTPPass string,
	SMTPInsecure bool, headers map[string]string, tlsPolicy mail.StartTLSPolicy) *DialerImpl {
	installGreetingDeadline()
	d := mail.NewDialer(SMTPHost, SMTPPort, SMTPUser, SMTPPass)
	d.TLSConfig = &tls.Config{
		InsecureSkipVerify: SMTPInsecure, //nolint:gosec
		ServerName:         SMTPHost,
	}
	d.StartTLSPolicy = tlsPolicy
	return &DialerImpl{
		dialer:  d,
		headers: headers,
	}
}

// FromHeader returns the headers to be added to the mail as from field
func (m DialerImpl) FromHeader() string {
	if _, ok := m.headers["from"]; !ok {
		return defaultFromHeader
	}
	return m.headers["from"]
}

func (m DialerImpl) DialAndSend(msg *mail.Message) error {
	return m.dialer.DialAndSend(msg)
}
