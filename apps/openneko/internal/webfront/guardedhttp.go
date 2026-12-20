package webfront

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"
)

// guardedResolver is nil (the system resolver) outside tests.
var guardedResolver *net.Resolver

// guardedClient checks each address at dial time, after DNS, so a name that
// resolves to a refused address is refused too. A redirect comes back as the
// response, so an allowed URL cannot lead to another target.
func guardedClient(refuse func(net.IP) error) *http.Client {
	dialer := &net.Dialer{
		Timeout:  30 * time.Second,
		Resolver: guardedResolver,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return errors.New("OpenNeko dials only a resolved IP address")
			}
			return refuse(ip)
		},
	}
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			ForceAttemptHTTP2:   true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func isLoopbackHostname(hostname string) bool {
	return hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1"
}

// guardedContextClient is guardedClient with a check that also reads the
// request's context. It keeps no idle connection, so a connection that one
// request was allowed to open never serves another request.
func guardedContextClient(refuse func(context.Context, net.IP) error) *http.Client {
	dialer := &net.Dialer{
		Timeout:  30 * time.Second,
		Resolver: guardedResolver,
		ControlContext: func(ctx context.Context, _, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return errors.New("OpenNeko dials only a resolved IP address")
			}
			return refuse(ctx, ip)
		},
	}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(address); err == nil {
			if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
				if err := refuse(ctx, ip); err != nil {
					n, _ := strconv.Atoi(port)
					return nil, &net.OpError{Op: "dial", Net: network, Addr: &net.TCPAddr{IP: ip, Port: n}, Err: err}
				}
			}
		}
		return dialer.DialContext(ctx, network, address)
	}
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         dial,
			TLSHandshakeTimeout: 10 * time.Second,
			ForceAttemptHTTP2:   true,
			DisableKeepAlives:   true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
