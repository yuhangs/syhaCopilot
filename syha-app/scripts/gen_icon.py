#!/usr/bin/env python3
"""Generate a simple PNG app icon for syha."""
import struct
import zlib
import os
import sys

def create_png(width, height, r, g, b):
    def chunk(chunk_type, data):
        c = chunk_type + data
        return struct.pack('>I', len(data)) + c + struct.pack('>I', zlib.crc32(c) & 0xffffffff)
    
    raw = b''
    for y in range(height):
        raw += b'\x00' + bytes([r, g, b]) * width
    
    ihdr = chunk(b'IHDR', struct.pack('>IIBBBBB', width, height, 8, 2, 0, 0, 0))
    idat = chunk(b'IDAT', zlib.compress(raw))
    iend = chunk(b'IEND', b'')
    
    return b'\x89PNG\r\n\x1a\n' + ihdr + idat + iend

if __name__ == '__main__':
    output_path = sys.argv[1] if len(sys.argv) > 1 else 'appicon.png'
    png_data = create_png(256, 256, 37, 99, 168)
    with open(output_path, 'wb') as f:
        f.write(png_data)
    print(f'Created {output_path} ({len(png_data)} bytes)')
