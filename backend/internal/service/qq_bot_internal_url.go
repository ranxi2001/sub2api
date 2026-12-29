package service

import (
	"fmt"
	"net"
	"strings"
)

func qqBotInternalBaseURL(host string, port int) string {
	host = strings.TrimSpace(host)
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	} else {
		host = ip.String()
	}
	return fmt.Sprintf("http://%s/v1", net.JoinHostPort(host, fmt.Sprint(port)))
}
