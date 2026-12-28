package middleware

import "testing"

func TestSupplierSelfRoute(t *testing.T) {
	for path, allowed := range map[string]bool{"user": true, "user/password": true, "user/totp/setup": true, "user/passkeys": true, "user/security/events": true, "user/aff/agent/groups": false, "user/platform-quotas": false, "keys": false, "admin/suppliers": false, "supplier/prices": true} {
		if supplierSelfRoute("/api/v1/"+path) != allowed {
			t.Errorf("unexpected supplier access for %s", path)
		}
	}
}
