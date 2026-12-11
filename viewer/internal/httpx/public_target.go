package httpx

import (
	"context"
	"errors"
	"net"
	"net/url"
)

func ValidPublicURL(u *url.URL) bool {
	if u == nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	port := u.Port()
	return port == "" || (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443")
}

func PublicTarget(ctx context.Context, u *url.URL) (net.IP, string, error) {
	if !ValidPublicURL(u) {
		return nil, "", errors.New("URL phải dùng HTTP(S) công khai trên cổng mặc định.")
	}
	port := "80"
	if u.Scheme == "https" {
		port = "443"
	}
	if u.Port() != "" {
		port = u.Port()
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
	if err != nil || len(addresses) == 0 {
		return nil, "", errors.New("Không tìm thấy máy chủ của URL.")
	}
	var selected net.IP
	for _, address := range addresses {
		if !isPublicIP(address.IP) {
			return nil, "", errors.New("URL phải trỏ tới một địa chỉ công khai.")
		}
		if selected == nil || (selected.To4() == nil && address.IP.To4() != nil) {
			selected = address.IP
		}
	}
	return selected, port, nil
}

func isPublicIP(ip net.IP) bool {
	if mapped := ip.To4(); mapped != nil {
		ip = mapped
	}
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if ip.To4() == nil {
		_, global, _ := net.ParseCIDR("2000::/3")
		if !global.Contains(ip) {
			return false
		}
	}
	blocked := []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "64:ff9b::/96", "64:ff9b:1::/48"}
	for _, cidr := range blocked {
		_, network, _ := net.ParseCIDR(cidr)
		if network.Contains(ip) {
			return false
		}
	}
	return true
}
