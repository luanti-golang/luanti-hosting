#!/usr/bin/env python3
"""Sends the first packet of a Luanti client to host:port and checks that the
server answers with a reliable SET_PEER_ID, then disconnects again.

usage: luanti-probe.py [host] port
"""
import socket
import sys

host, port = ("127.0.0.1", sys.argv[1]) if len(sys.argv) == 2 else sys.argv[1:3]
addr = (host, int(port))
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(2)
# protocol id, sender peer id 0 (new peer), channel 0, ORIGINAL with no payload
s.sendto(b"\x4f\x45\x74\x03\x00\x00\x00\x01", addr)
try:
    data = s.recv(1024)
except OSError as e:
    sys.exit(f"no answer from {host}:{port}: {e}")
# protocol id, sender peer id, channel, RELIABLE(3), seqnum, CONTROL(0), SET_PEER_ID(1), peer id
if len(data) < 14 or data[:4] != b"\x4f\x45\x74\x03" or data[7] != 3 or data[10:12] != b"\x00\x01":
    sys.exit("unexpected answer: " + data.hex())
peer = data[12:14]
s.sendto(b"\x4f\x45\x74\x03" + peer + b"\x00\x00\x03", addr)  # CONTROL DISCONNECT
print(f"{host}:{port} answered, peer id {int.from_bytes(peer, 'big')}")
