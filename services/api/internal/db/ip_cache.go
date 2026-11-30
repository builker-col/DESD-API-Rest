package db

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"time"
)

type ipCache struct {
	ipMu        sync.RWMutex
	ipExpiresAt time.Time
	exactIPs    map[string]bool
	cidrNets    []netip.Prefix
}

func (s *ipCache) InvalidateIPCache() {
	s.ipMu.Lock()
	s.ipExpiresAt = time.Time{}
	s.ipMu.Unlock()
}

func (s *ipCache) IsIPAllowed(ctx context.Context, rawIP string, load func(context.Context) ([]string, error)) (bool, error) {
	ipStr := strings.TrimSpace(rawIP)
	if ipStr == "" {
		return false, nil
	}

	s.ipMu.RLock()
	valid := time.Now().Before(s.ipExpiresAt)
	exact := s.exactIPs
	nets := s.cidrNets
	s.ipMu.RUnlock()

	if !valid {
		if err := s.refreshIPCache(ctx, load); err != nil {
			return false, err
		}
		s.ipMu.RLock()
		exact = s.exactIPs
		nets = s.cidrNets
		s.ipMu.RUnlock()
	}

	if exact[ipStr] {
		return true, nil
	}
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false, nil
	}
	addr = addr.Unmap()
	if exact[addr.String()] {
		return true, nil
	}
	for _, pfx := range nets {
		if pfx.Contains(addr) {
			return true, nil
		}
	}
	return false, nil
}

func (s *ipCache) refreshIPCache(ctx context.Context, load func(context.Context) ([]string, error)) error {
	ips, err := load(ctx)
	if err != nil {
		return err
	}
	exact := make(map[string]bool)
	var nets []netip.Prefix
	for _, ip := range ips {
		ip = strings.TrimSpace(ip)
		if strings.Contains(ip, "/") {
			if pfx, err := netip.ParsePrefix(ip); err == nil {
				nets = append(nets, pfx)
			}
		} else {
			exact[ip] = true
		}
	}

	s.ipMu.Lock()
	s.exactIPs = exact
	s.cidrNets = nets
	s.ipExpiresAt = time.Now().Add(15 * time.Second)
	s.ipMu.Unlock()
	return nil
}

type ipRows interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func scanIPs(rows ipRows) ([]string, error) {
	var ips []string
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		ips = append(ips, ip)
	}
	return ips, rows.Err()
}

func (s *SQLServerStore) IsIPAllowed(ctx context.Context, rawIP string) (bool, error) {
	return s.ipCache.IsIPAllowed(ctx, rawIP, s.activeIPs)
}

func (s *SQLServerStore) activeIPs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.QueryContext(ctx, `SELECT ip FROM dbo.allowed_ips WHERE is_active = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIPs(rows)
}
