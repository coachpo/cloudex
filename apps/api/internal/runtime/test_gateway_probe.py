import unittest
from unittest.mock import patch

from gateway_probe import probe


class GatewayProbeTest(unittest.TestCase):
    def test_dials_configured_origin(self):
        cases = (
            ("https://[::1]", ("::1", 443)),
            ("https://[2001:db8::abcd]", ("2001:db8::abcd", 443)),
            ("https://[::1]:8443", ("::1", 8443)),
            ("https://gateway.example.test", ("gateway.example.test", 443)),
            ("http://cloudex-gateway:8081", ("cloudex-gateway", 8081)),
        )
        for origin, address in cases:
            with self.subTest(origin=origin), patch("socket.create_connection", side_effect=ConnectionRefusedError) as dial:
                self.assertEqual(probe({"origin": origin, "token": "fixture"}), 15)
                dial.assert_called_once()
                self.assertEqual(dial.call_args.args[0], address)
