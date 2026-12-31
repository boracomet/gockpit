"""Gockpit for Python 3.9 or newer: sells hosting from a program of your own. No dependencies.

    shop = Shop("panel.example.com", os.environ["GOCKPIT"])
    made = shop.make(order="A-1001", email="ada@example.com", package="Starter", domain="example.com")
    return redirect(shop.link("A-1001"))  # one click, without a password
"""

import base64
import hashlib
import hmac
import http.client
import json
import re
import ssl
import time
from urllib.parse import quote


class GockpitError(Exception):
    """Something the panel said no to. field names the value that is not right, status is the one of HTTP or 0."""

    def __init__(self, text, field="", status=0):
        super().__init__(text)
        self.field, self.status = field, status


def _filled(fields):
    return {k: v for k, v in fields.items() if v is not None and v != "" and v is not False}


def _key(der):
    """The public key inside a certificate: the seventh field of its first part, or the sixth when no version stands there."""

    def part(data, at):
        size, start = data[at + 1], at + 2
        if size & 0x80:
            n = size & 0x7F
            size, start = int.from_bytes(data[start:start + n], "big"), start + n
        return data[at], start, start + size

    _, at, _ = part(der, 0)
    _, at, _ = part(der, at)
    if der[at] == 0xA0:
        at = part(der, at)[2]
    for _ in range(5):  # number, algorithm, issuer, dates, name
        at = part(der, at)[2]
    return der[at:part(der, at)[2]]


class Shop:
    def __init__(self, host, password, port=8443, pin=""):
        """pin is the fingerprint of the panel's key, sha256//…, only for a panel whose certificate nobody signed."""
        if not host or not password:
            raise GockpitError("The address of the panel and an app password are needed.")
        if pin and not re.fullmatch(r"sha256//[A-Za-z0-9+/]{43}=", pin):
            raise GockpitError("The fingerprint of the panel has to look like sha256//….")
        self._host, self._port, self._password, self._pin = host, port, password, pin

    def choices(self):
        """Packages, programs, servers and languages an order can choose from. Good for testing the connection, too."""
        return self.call("order_choices")

    def make(self, order, email, package, **more):
        """Sets up an order. The same number again answers with the same account and makes nothing twice."""
        return self.call("make_order", _filled({**more, "order": order, "email": email, "package": package}))["data"]

    def show(self, order):
        """How an order stands, and everything its customer has to know."""
        return self.call("show_order", {"order": order})

    def all(self):
        """All orders with their disk space and traffic in MB."""
        return self.call("list_orders")

    def wait(self, order, seconds=300):
        """Waits until the website of an order is ready."""
        end = time.monotonic() + seconds
        while True:
            o = self.show(order)
            if o["state"] != "working" or time.monotonic() >= end:
                return o
            time.sleep(3)

    def change(self, order, **fields):
        """Changes package, password, email or name."""
        self.call("change_order", {**_filled(fields), "order": order})

    def more(self, order, **extras):
        """Extras on top of the package, such as disk=5120, domains=2. 0 takes one back."""
        self.call("give_order_more", {**extras, "order": order})

    def pause(self, order):
        self.call("pause_order", {"order": order, "on": True})

    def resume(self, order):
        self.call("pause_order", {"order": order, "on": False})

    def remove(self, order):
        """Deletes the account of an order. Its backups stay in the panel."""
        self.call("remove_order", {"order": order, "confirm": order})

    def link(self, order, open="panel"):
        """An address that signs in once, within two minutes. Make it when somebody clicks. open: panel, sites, files,
        databases, mail, dns, backups, apps, usage, or app for the installed program."""
        return self.call("order_link", {"order": order, "open": open})["data"]["link"]

    def call(self, name, fields=None):
        """Any tool of the panel by its name. GET /api on the panel lists them."""
        tls = ssl.create_default_context()
        if self._pin:  # the key itself is checked below, before anything is sent
            tls.check_hostname, tls.verify_mode = False, ssl.CERT_NONE
        c = http.client.HTTPSConnection(self._host, self._port, timeout=90, context=tls)
        try:
            c.connect()
            if self._pin:
                key = _key(c.sock.getpeercert(binary_form=True))
                if not hmac.compare_digest("sha256//" + base64.b64encode(hashlib.sha256(key).digest()).decode(), self._pin):
                    raise GockpitError("This is not the panel: its key has another fingerprint.")
            c.request("POST", "/api/" + quote(name, safe=""), json.dumps(fields or {}).encode(),
                      {"Content-Type": "application/json", "Accept": "application/json", "Authorization": "Bearer " + self._password})
            res = c.getresponse()
            raw = res.read()
        except (OSError, http.client.HTTPException) as e:
            raise GockpitError(f"The panel does not answer: {e}") from e
        finally:
            c.close()
        try:
            out = json.loads(raw)
        except ValueError:
            out = None
        if res.status != 200 or out is None:
            bad = out.get("error", {}) if isinstance(out, dict) else {}
            raise GockpitError(bad.get("text") or f"The panel answered with status {res.status}.", bad.get("field") or "", res.status)
        if isinstance(out, dict) and (out.get("work") or {}).get("error"):
            raise GockpitError(out["work"]["error"])
        return out


def genuine(header, body, secret, age=300):
    """Tells whether a message really comes from the panel: header is X-Gockpit-Signature, body the raw bytes, secret
    what "Notifications" showed when the address was added."""
    m = re.fullmatch(r"t=([0-9]{1,12}),v1=([0-9a-f]{64})", header or "")
    if not m or abs(time.time() - int(m[1])) > age:
        return False
    return hmac.compare_digest(hmac.new(secret.encode(), m[1].encode() + b"." + body, hashlib.sha256).hexdigest(), m[2])
