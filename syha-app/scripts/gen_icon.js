#!/usr/bin/env node
/**
 * Generate a simple PNG app icon for syha.
 * Usage: node scripts/gen_icon.js [output_path]
 */
const fs = require('fs');
const zlib = require('zlib');

const WIDTH = 256;
const HEIGHT = 256;
const R = 37, G = 99, B = 168; // syha brand blue

function createChunk(type, data) {
  const combined = Buffer.concat([type, data]);
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length, 0);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(zlib.crc32(combined), 0);
  return Buffer.concat([length, combined, crc]);
}

// Build raw pixel data (filter byte + RGB pixels per row)
const bytesPerRow = 1 + WIDTH * 3; // filter byte + RGB pixels
const raw = Buffer.alloc(HEIGHT * bytesPerRow);
for (let y = 0; y < HEIGHT; y++) {
  raw[y * bytesPerRow] = 0; // no filter
  for (let x = 0; x < WIDTH; x++) {
    const offset = y * bytesPerRow + 1 + x * 3;
    raw[offset] = R;
    raw[offset + 1] = G;
    raw[offset + 2] = B;
  }
}

// Build IHDR chunk
const ihdrData = Buffer.alloc(13);
ihdrData.writeUInt32BE(WIDTH, 0);
ihdrData.writeUInt32BE(HEIGHT, 4);
ihdrData[8] = 8;  // bit depth
ihdrData[9] = 2;  // color type (RGB)

const ihdr = createChunk(Buffer.from('IHDR'), ihdrData);
const idat = createChunk(Buffer.from('IDAT'), zlib.deflateSync(raw));
const iend = createChunk(Buffer.from('IEND'), Buffer.alloc(0));

// PNG signature
const signature = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);
const png = Buffer.concat([signature, ihdr, idat, iend]);

const outputPath = process.argv[2] || 'appicon.png';
fs.writeFileSync(outputPath, png);
console.log(`Created ${outputPath} (${png.length} bytes)`);
