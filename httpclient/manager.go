package httpclient

// http client 编译后代码包增加1.94MB

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lazygo/lazygo/httpclient/httpdns"
	"github.com/lazygo/pkg/logger"
	"github.com/patrickmn/go-cache"
	"go4.org/netipx"
)

var (
	dnsResolverProto     = "udp" // Protocol to use for the DNS resolver
	dnsResolverTimeoutMs = 5000  // Timeout (ms) for the DNS resolver (optional)
)

var dnscache = cache.New(2*time.Minute, 10*time.Minute)

type Manager struct {
	logger   *slog.Logger
	resolver *net.Resolver
	httpdns  httpdns.HTTPDNS
}

type specifiedIPCtxKey struct{}
type SpecifiedIP []netip.Addr

type Config struct {
	DNSResolverAddr string `json:"dns"`
	HTTPDNSAdapter  string `json:"httpdns"`
}

type HttpConfig struct {
	Timeout             time.Duration
	TLSConfig           *tls.Config
	ProxyURL            *url.URL
	DialerTimeout       time.Duration
	MaxIdleConnsPerHost int
}

func New(conf *Config, options ...Option) *Manager {
	m := &Manager{logger: slog.Default().With("component", "httpclient")}
	for _, option := range options {
		option(m)
	}
	if conf.DNSResolverAddr != "" {
		m.resolver = resolver(conf.DNSResolverAddr)
	}
	if conf.HTTPDNSAdapter != "" {
		httpdns, err := httpdns.Instance(conf.HTTPDNSAdapter)
		if err == nil {
			m.httpdns = httpdns
		}
	}
	return m
}

func (m *Manager) Transport(config *HttpConfig) *http.Transport {
	dialer := &net.Dialer{
		Timeout:  config.DialerTimeout,
		Resolver: m.resolver,
	}
	if config.DialerTimeout == 0 {
		dialer.Timeout = 5 * time.Second
	}

	tlsClientConfig := &tls.Config{InsecureSkipVerify: true}
	if config.TLSConfig != nil {
		tlsClientConfig = config.TLSConfig
	}

	tr := &http.Transport{
		MaxIdleConnsPerHost: config.MaxIdleConnsPerHost,
		TLSClientConfig:     tlsClientConfig,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			separator := strings.LastIndex(addr, ":")
			if separator == -1 {
				return nil, fmt.Errorf("invalid address: %s", addr)
			}
			port, err := strconv.Atoi(addr[separator+1:])
			if err != nil {
				return nil, fmt.Errorf("parse port %s fail: %w", addr[separator+1:], err)
			}
			addrs := make([]netip.AddrPort, 0)
			if ipp, err := netip.ParseAddrPort(addr); err != nil || !ipp.IsValid() {
				if ips, ok := ctx.Value(specifiedIPCtxKey{}).(SpecifiedIP); ok && len(ips) > 0 {
					// specified ip from request
					// addr = ips[rand.Intn(len(ips))].String() + addr[separator:]
					for _, ip := range ips {
						addrs = append(addrs, netip.AddrPortFrom(ip, uint16(port)))
					}
				} else {
					ips, err := m.lookupHost(ctx, addr[:separator])
					if err != nil {
						logger.LoggerFor(ctx, m.logger, "httpclient").ErrorContext(ctx, "resolve DNS failed", "address", addr, "err", err)
						return nil, fmt.Errorf("resolve dns fail: %w", err)
					}
					for _, ip := range ips {
						addrs = append(addrs, netip.AddrPortFrom(ip, uint16(port)))
					}
				}
			} else {
				addrs = append(addrs, ipp)
			}

			if len(addrs) == 0 {
				return nil, fmt.Errorf("no record found for %s", addr)
			}

			var conn net.Conn
			for _, addr := range addrs {
				conn, err = dialer.DialContext(ctx, network, addr.String())
				if err != nil {
					continue
				}
				break
			}
			if err != nil {
				return conn, err
			}

			return conn, nil
		},
	}

	if config.ProxyURL != nil {
		if strings.HasPrefix(strings.ToLower(config.ProxyURL.Scheme), "env") {
			tr.Proxy = http.ProxyFromEnvironment
		} else {
			tr.Proxy = http.ProxyURL(config.ProxyURL)
		}
	}

	return tr
}

func (m *Manager) lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {

	var addrs []netip.Addr
	log := logger.LoggerFor(ctx, m.logger, "httpclient")

	if ips, found := dnscache.Get(host); found {
		log.DebugContext(ctx, "DNS cache hit", "host", host, "addresses", ips.([]netip.Addr))
		return ips.([]netip.Addr), nil
	}

	//获取dns IP
	resolver := m.resolver
	if m.resolver == nil {
		resolver = net.DefaultResolver
	}
	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		log.ErrorContext(ctx, "DNS lookup failed; trying HTTPDNS", "host", host, "err", err)
	}

	if err == nil && len(ips) > 0 {
		for _, ip := range ips {
			log.DebugContext(ctx, "DNS address resolved", "host", host, "address", ip.String())
			addr, ok := netipx.FromStdIP(ip.IP)
			if !ok {
				log.ErrorContext(ctx, "invalid DNS address", "host", host, "address", ip.String())
				continue
			}
			addrs = append(addrs, addr)
		}
	}
	if len(addrs) > 0 {
		dnscache.Set(host, addrs, cache.DefaultExpiration)
		return addrs, nil
	}
	// 请求其他的DNS服务
	if m.httpdns != nil {
		log.DebugContext(ctx, "resolving host with HTTPDNS", "host", host)
		addrs, err = m.httpdns.LookupIPAddr(ctx, host)
		if err != nil {
			log.ErrorContext(ctx, "HTTPDNS lookup failed", "host", host, "err", err)
		}
		if err == nil && len(addrs) > 0 {
			dnscache.Set(host, addrs, cache.DefaultExpiration)
			return addrs, nil
		}
	}

	return nil, fmt.Errorf("no record found for %s", host)
}

func resolver(dns string) *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{
				Timeout: time.Duration(dnsResolverTimeoutMs) * time.Millisecond,
			}
			return d.DialContext(ctx, dnsResolverProto, dns)
		},
	}
}

func (m *Manager) Client(config *HttpConfig) *Client {
	client := http.Client{Transport: m.Transport(config)}
	client.Timeout = config.Timeout
	return &Client{
		Client: client,
		logger: m.logger,
	}
}
