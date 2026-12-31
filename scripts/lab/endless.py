#!/usr/bin/env python3
"""endless.py [PORT]: a server whose folder has no end. With a port it speaks FTP there, without one it is the SFTP part of
an SSH server and speaks over its standard input and output."""
import socket, struct, sys, threading


def names(start):
    for n in range(start, start + 1000):
        yield b"%0140d.php" % n


def sftp():
    i, o = sys.stdin.buffer, sys.stdout.buffer
    num = lambda n: struct.pack(">I", n)
    text = lambda s: num(len(s)) + s

    def send(b):
        o.write(num(len(b)) + b)
        o.flush()

    n = 0
    while len(head := i.read(4)) == 4:
        m = i.read(struct.unpack(">I", head)[0])
        kind, id = m[0], m[1:5]
        if kind == 1:  # hello
            send(b"\x02" + num(3))
        elif kind == 16:  # the full name of a folder
            send(b"\x68" + id + num(1) + text(b"/endless") + text(b"") + num(0))
        elif kind == 11:  # open a folder
            send(b"\x66" + id + text(b"h"))
        elif kind == 12:  # what is in it
            send(b"\x68" + id + num(1000) + b"".join(text(x) + text(b"") + num(4) + num(0o100644) for x in names(n)))
            n += 1000
        else:
            send(b"\x65" + id + num(0) + text(b"") + text(b""))


def ftp(port):
    def flood(l):
        c, _ = l.accept()
        n = 0
        try:
            while True:
                c.sendall(b"".join(b"-rw-r--r-- 1 a a 1 Jan 01 2024 " + x + b"\r\n" for x in names(n)))
                n += 1000
        except OSError:
            c.close()

    def talk(c):
        say = lambda s: c.sendall(s.encode() + b"\r\n")
        say("220 hello")
        for line in c.makefile("rb"):
            word = line.split()[0].upper() if line.split() else b""
            if word == b"USER":
                say("331 password")
            elif word == b"PASS":
                say("230 in")
            elif word == b"FEAT":
                say("211 none")
            elif word in (b"EPSV", b"PASV"):
                l = socket.create_server(("127.0.0.1", 0))
                threading.Thread(target=flood, args=(l,), daemon=True).start()
                p = l.getsockname()[1]
                say(f"229 ok (|||{p}|)" if word == b"EPSV" else f"227 ok (127,0,0,1,{p >> 8},{p & 255})")
            elif word == b"LIST":
                say("150 here")
            elif word == b"QUIT":
                say("221 bye")
                return
            else:
                say("200 ok")

    l = socket.create_server(("127.0.0.1", port))
    while True:
        c, _ = l.accept()
        threading.Thread(target=talk, args=(c,), daemon=True).start()


ftp(int(sys.argv[1])) if len(sys.argv) > 1 else sftp()
