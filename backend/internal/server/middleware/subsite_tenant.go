package middleware

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net"
	"strings"
)

func SubsiteTenant(s *service.SubsiteService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if s == nil {
			c.Next()
			return
		}
		host := strings.ToLower(strings.TrimSuffix(c.Request.Host, "."))
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		site, known, err := s.Resolve(c.Request.Context(), host)
		if err != nil {
			c.AbortWithStatusJSON(404, gin.H{"code": 404, "reason": "SITE_UNAVAILABLE", "message": "Site unavailable"})
			return
		}
		if known {
			c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), site))
		}
		c.Next()
	}
}
