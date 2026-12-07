#!/usr/bin/env python3
"""Sends the first packet of a Luanti client to host:port and checks that the
server answers with a reliable SET_PEER_ID, then disconnects again.

With --session, it keeps the session open instead: it checks that the server
acknowledges a reliable packet, runs the given command (e.g. a restart of the
agent), and checks again that the server acknowledges the same peer. The
server only accepts a peer's packets from the address the peer started from,
so the second check fails if the path to it changed the source address.

usage: luanti-probe.py [host] port
       luanti-probe.py --session [host] port -- command...
"""
import socket
import subprocess
import sys
import time

PROTO = b"\x4f\x45\x74\x03"
SEQNUM_INITIAL = 65500

args = sys.argv[1:]
session, command = False, []
if args and args[0] == "--session":
    session = True
    args = args[1:]
    if "--" not in args:
        sys.exit("--session needs -- command...")
    i = args.index("--")
    args, command = args[:i], args[i + 1:]
host, port = ("127.0.0.1", args[0]) if len(args) == 1 else args[:2]
addr = (host, int(port))
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(2)
# protocol id, sender peer id 0 (new peer), channel 0, ORIGINAL with no payload
s.sendto(PROTO + b"\x00\x00\x00\x01", addr)
try:
    data = s.recv(1024)
except OSError as e:
    sys.exit(f"no answer from {host}:{port}: {e}")
# protocol id, sender peer id, channel, RELIABLE(3), seqnum, CONTROL(0), SET_PEER_ID(1), peer id
if len(data) < 14 or data[:4] != PROTO or data[7] != 3 or data[10:12] != b"\x00\x01":
    sys.exit("unexpected answer: " + data.hex())
peer = data[12:14]


def ack(seqnum):
    # CONTROL(0) ACK(0) seqnum, from our peer id on channel 0
    s.sendto(PROTO + peer + b"\x00\x00\x00" + seqnum, addr)


def acknowledged(seqnum, wait=10):
    """Sends a reliable TOSERVER_INIT with seqnum and waits for the server's
    ACK, acknowledging the server's own reliable packets meanwhile."""
    # command 2, serialization version 29, no compression, network protocol
    # 37 to 127 (the server picks its own maximum), player name; the server
    # ignores a repeated one, but its connection layer still acknowledges it
    name = b"probe"
    init = b"\x00\x02" + b"\x1d" + b"\x00\x00" + b"\x00\x25" + b"\x00\x7f" + len(name).to_bytes(2, "big") + name
    packet = PROTO + peer + b"\x00" + b"\x03" + seqnum.to_bytes(2, "big") + b"\x01" + init
    end = time.monotonic() + wait
    while time.monotonic() < end:
        s.sendto(packet, addr)
        s.settimeout(1)
        try:
            while True:
                d = s.recv(2048)
                if len(d) < 8 or d[:4] != PROTO:
                    continue
                if d[7] == 3 and len(d) >= 10:  # the server's reliable packet
                    ack(d[8:10])
                    d = d[:7] + d[10:]
                if len(d) >= 11 and d[7] == 0 and d[8] == 0 and int.from_bytes(d[9:11], "big") == seqnum:
                    return True
        except OSError:
            pass
    return False


if not session:
    s.sendto(PROTO + peer + b"\x00\x00\x03", addr)  # CONTROL DISCONNECT
    print(f"{host}:{port} answered, peer id {int.from_bytes(peer, 'big')}")
    sys.exit(0)

if not acknowledged(SEQNUM_INITIAL):
    sys.exit(f"{host}:{port} does not acknowledge peer {int.from_bytes(peer, 'big')}")
print(f"{host}:{port} acknowledges peer {int.from_bytes(peer, 'big')}; running: {' '.join(command)}")
subprocess.run(command, check=True)
ok = acknowledged(SEQNUM_INITIAL + 1, wait=20)
s.sendto(PROTO + peer + b"\x00\x00\x03", addr)  # CONTROL DISCONNECT
if not ok:
    sys.exit(f"{host}:{port} no longer acknowledges peer {int.from_bytes(peer, 'big')}: the session did not survive")
print(f"{host}:{port} still acknowledges peer {int.from_bytes(peer, 'big')}: the session survived")
