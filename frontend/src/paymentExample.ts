export const paymentExample = String.raw`import hashlib
import hmac
import json
import os
import re
import secrets
import sqlite3
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qsl, urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, build_opener

origin = os.environ["PUBLIC_URL"].rstrip("/")
pid = os.environ["PID"]
key = os.environ["KEY"]
notify = os.environ["NOTIFY_URL"]
if not origin.startswith("https://") or not pid or not key:
    raise ValueError("请检查 PUBLIC_URL、PID 和 KEY")
if not notify.startswith("https://") or urlsplit(notify).path != "/notify" or "?" in notify:
    raise ValueError("示例要求通知地址为 https://你的域名/notify")

def sign(fields):
    pairs = [f"{name}={fields[name]}" for name in sorted(fields)
             if name not in ("sign", "sign_type") and fields[name] != ""]
    return hashlib.md5(("&".join(pairs) + key).encode("utf-8")).hexdigest()

db = sqlite3.connect("merchant.sqlite", timeout=1)
db.execute("""CREATE TABLE IF NOT EXISTS purchases(
    merchant TEXT, ref TEXT, money TEXT, method TEXT, name TEXT,
    trade TEXT UNIQUE, PRIMARY KEY(merchant, ref))""")
db.execute("""CREATE TABLE IF NOT EXISTS deliveries(
    trade TEXT PRIMARY KEY, merchant TEXT, ref TEXT, UNIQUE(merchant, ref))""")

def create():
    ref = secrets.token_hex(12)
    fields = dict(pid=pid, type=os.getenv("METHOD", "wxpay"),
                  out_trade_no=ref, name="接入验收", money=os.getenv("MONEY", "1.00"),
                  notify_url=notify, return_url=os.getenv("RETURN_URL", ""))
    if not re.fullmatch(r"[0-9]{1,9}\.[0-9]{2}", fields["money"]) or fields["money"] == "0.00":
        raise ValueError("示例金额请使用两位小数的正数")
    with db:
        db.execute("INSERT INTO purchases VALUES(?,?,?,?,?,NULL)",
                   (pid, ref, fields["money"], fields["type"], fields["name"]))
    fields["sign"] = sign(fields)
    fields["sign_type"] = "MD5"
    print(origin + "/submit.php?" + urlencode(fields))

class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None

def accept(params):
    required = {"pid", "trade_no", "out_trade_no", "name", "type",
                "money", "trade_status", "sign", "sign_type"}
    if set(params) not in (required, required | {"param"}):
        return False
    if params["pid"] != pid or params["sign_type"] != "MD5":
        return False
    if not hmac.compare_digest(params["sign"].encode(), sign(params).encode()):
        return False
    if params["trade_status"] != "TRADE_SUCCESS":
        return False
    ref, trade = params["out_trade_no"], params["trade_no"]
    row = db.execute("SELECT money,method,name,trade FROM purchases WHERE merchant=? AND ref=?",
                     (pid, ref)).fetchone()
    if not row or not trade or row[:3] != (params["money"], params["type"], params["name"]):
        return False
    if row[3] is not None:
        return row[3] == trade
    body = urlencode(dict(act="order", pid=pid, key=key,
                          trade_no=trade, out_trade_no=ref)).encode()
    with build_opener(NoRedirect).open(origin + "/api.php", body, timeout=4) as response:
        order = json.load(response)
    if order.get("code") != 1 or order.get("status") != 1:
        return False
    if any(order.get(field) != params[field] for field in required - {"sign","sign_type"}):
        return False
    if order.get("param", "") != params.get("param", ""):
        return False
    with db:
        updated = db.execute("""UPDATE purchases SET trade=?
            WHERE merchant=? AND ref=? AND trade IS NULL""", (trade, pid, ref))
        if updated.rowcount == 1:
            db.execute("INSERT INTO deliveries VALUES(?,?,?)", (trade, pid, ref))
        else:
            return db.execute("SELECT trade FROM purchases WHERE merchant=? AND ref=?",
                              (pid, ref)).fetchone() == (trade,)
    return True

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        try:
            url = urlsplit(self.path)
            pairs = parse_qsl(url.query, keep_blank_values=True, strict_parsing=True,
                              errors="strict", max_num_fields=16)
            fields = dict(pairs)
            ok = url.path == "/notify" and len(fields) == len(pairs) and accept(fields)
            status = 200 if ok else 400
        except (ValueError, OSError, sqlite3.Error):
            status = 503
        self.send_response(status)
        self.send_header("Content-Type", "text/plain")
        self.end_headers()
        self.wfile.write(b"success" if status == 200 else b"fail")

if __name__ == "__main__":
    if sys.argv[1:] == ["create"]:
        create()
    elif sys.argv[1:] == ["serve"]:
        HTTPServer(("127.0.0.1", 8090), Handler).serve_forever()
    else:
        raise SystemExit("python3 merchant.py create | serve")`
