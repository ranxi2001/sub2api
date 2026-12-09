"""CI-only real HTTP checks for opt-in web replicas on an isolated network."""
import http.client
import json
import unittest

import test_fullapp_bootstrap as bootstrap


class WebReplicaTest(bootstrap.RealApplicationBootstrapTest):
    def configure_application(self, cfg):
        cfg["runtime"]["serve_web"] = True

    def http(self, port, path, method="GET", body=None, token=None):
        connection = http.client.HTTPConnection(*port, timeout=5)
        try:
            headers = {"Host": "web.fixture.invalid"}
            if body is not None:
                headers["Content-Type"] = "application/json"
            if token:
                headers["Authorization"] = "Bearer " + token
            connection.request(method, path, json.dumps(body) if body else None, headers)
            response = connection.getresponse()
            return response.status, response.read(2 * 1024 * 1024)
        finally:
            connection.close()

    # Override the inherited test: this fixture uses the same two real server
    # processes but exercises panel routing, authentication and shared settings.
    def test_full_application_bootstrap_readiness_and_signal_drain(self):
        def setting(key, value):
            self.assertTrue(key.replace("_", "").isalnum())
            self.assertTrue(value.replace(" ", "").isalnum())
            bootstrap.docker("exec", self.pg, "psql", "-U", "postgres", "-d",
                "bootstrap_fixture", "-v", "ON_ERROR_STOP=1", "-c",
                "INSERT INTO settings (key,value) VALUES ('" + key + "','" + value +
                "') ON CONFLICT (key) DO UPDATE SET value=excluded.value")

        setting("registration_enabled", "true")
        setting("email_verify_enabled", "false")
        setting("site_name", "ReplicaBefore")
        for port in self.ports:
            status, html = self.http(port, "/login")
            self.assertEqual(status, 200)
            self.assertIn(b"ReplicaBefore", html)
            status, data = self.http(port, "/api/v1/settings/public")
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(data)["data"]["site_name"], "ReplicaBefore")
            self.assertEqual(self.http(port, "/api/v1/user/profile")[0], 401)
            self.assertEqual(self.http(port, "/api/v1/admin/users")[0], 401)

        status, body = self.http(self.ports[0], "/api/v1/auth/register", "POST",
                                {"email": "replica@fixture.invalid",
                                 "password": "FixturePassword917x"})
        self.assertEqual(status, 200, "synthetic registration must succeed")
        token = json.loads(body)["data"]["access_token"]
        for port in self.ports:
            status, profile = self.http(port, "/api/v1/user/profile", token=token)
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(profile)["data"]["email"], "replica@fixture.invalid")
        self.phase("shared-jwt-user-read-across-web-replicas")
        setting("site_name", "ReplicaAfter")
        for port in self.ports:
            bootstrap.eventually(lambda port=port: b"ReplicaAfter" in self.http(port, "/")[1],
                                 12, "peer settings expire in embedded HTML")
        self.phase("peer-written-html-settings-refreshed")


if __name__ == "__main__":
    unittest.main()
