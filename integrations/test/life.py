"""The life of an order with the library for Python, against a real panel: HOST= PORT= APP= PIN= PACKAGE= LARGER= python3 life.py"""

import hashlib
import hmac
import os
import sys
import time

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "python"))
from gockpit import GockpitError, Shop, genuine  # noqa: E402

E = os.environ
N = E.get("N", "7")
at = {"host": E["HOST"], "port": int(E["PORT"]), "password": E["APP"], "pin": E["PIN"]}
shop, order, mail = Shop(**at), "py-" + N, f"py{N}@shops.example"
bad = 0


def good(what, f):
    global bad
    try:
        x = f()
    except GockpitError as e:
        print(e)
        x = False
    print(("ok   " if x else "BAD  ") + what)
    bad = bad if x else 1


def fails(f, field=None):
    try:
        f()
    except GockpitError as e:
        return field is None or e.field == field
    return False


def signature():
    t = int(time.time())
    sign = hmac.new(b"s", b"%d.{}" % t, hashlib.sha256).hexdigest()
    return genuine(f"t={t},v1={sign}", b"{}", "s") and not genuine(f"t={t},v1={sign}", b"{ }", "s") and not genuine(None, b"{}", "s")


def more():
    a = shop.show(order)["disk_limit"]
    shop.more(order, disk=1024)
    return shop.show(order)["disk_limit"] == a + 1024


good("test", lambda: any(p["name"] == E["PACKAGE"] for p in shop.choices()["packages"]))
good("another key", lambda: fails(Shop(**{**at, "pin": "sha256//" + "A" * 43 + "="}).choices))
good("no key", lambda: fails(Shop(**{**at, "pin": ""}).choices))
good("make", lambda: shop.make(order, mail, E["PACKAGE"], domain=f"py{N}.shops.example", name="Ada Söz", locale="tr")["letter"]["text"].startswith("Merhaba Ada Söz"))
good("again", lambda: shop.make(order, "x@shops.example", E["PACKAGE"])["login"] == mail)
good("ready", lambda: shop.wait(order, 120)["state"] == "ready")
good("link", lambda: "/login/link?word=" in shop.link(order))
print("link " + shop.link(order))
good("larger", lambda: shop.change(order, package=E["LARGER"]) or shop.show(order)["package"] == E["LARGER"])
good("more", more)
good("pause", lambda: shop.pause(order) or [o["state"] for o in shop.all() if o["order"] == order] == ["paused"])
good("resume", lambda: shop.resume(order) or shop.wait(order)["state"] == "ready")
good("refused", lambda: fails(lambda: shop.make("py-x" + N, "y@shops.example", "Yok"), "package") and fails(lambda: shop.call("list_accounts")))
good("signature", signature)
good("remove", lambda: shop.remove(order) or shop.remove(order) or shop.show(order)["state"] == "gone")
sys.exit(bad)
