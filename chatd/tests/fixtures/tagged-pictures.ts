import { readFileSync } from "node:fs";
import { join } from "node:path";
import { deflateSync } from "node:zlib";

const onePixelWebP = new Uint8Array(Buffer.from("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA", "base64"));

export type PictureBytes = Uint8Array<ArrayBuffer>;

export const latitudeOfThePhonePhoto = Buffer.from("00000025000000010000002100000001", "hex");

export function sidewaysPhonePhoto(): PictureBytes {
	return new Uint8Array(readFileSync(join(import.meta.dir, "sideways-phone-photo.jpg")));
}

export function plainJPEG(): PictureBytes {
	return ffmpegOutput(["-f", "lavfi", "-i", "testsrc=size=32x16", "-frames:v", "1", "-bitexact", "-c:v", "mjpeg", "-f", "image2pipe", "-"]);
}

export function pixelsOf(bytes: Uint8Array): PictureBytes {
	return ffmpegOutput(["-noautorotate", "-i", "-", "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-"], bytes);
}

export function pictureSizeOf(bytes: Uint8Array): string {
	const probe = Bun.spawnSync(["ffprobe", "-v", "error", "-show_entries", "stream=width,height", "-of", "csv=p=0:s=x", "-"], { stdin: bytes });
	return probe.stdout.toString().trim();
}

export function ffmpegOutput(ffmpegArguments: string[], input?: Uint8Array): PictureBytes {
	const run = Bun.spawnSync(["ffmpeg", "-loglevel", "error", ...ffmpegArguments], { stdin: input ?? "ignore" });
	if (run.exitCode !== 0) throw new Error(`ffmpeg failed: ${run.stderr.toString()}`);
	return new Uint8Array(run.stdout);
}

export function jpegSegment(marker: number, payload: Uint8Array): Buffer {
	const header = Buffer.from([0xff, marker, 0, 0]);
	header.writeUInt16BE(payload.length + 2, 2);
	return Buffer.concat([header, payload]);
}

export function jpegWith(...segments: Buffer[]): PictureBytes {
	return spliced(plainJPEG(), 2, segments);
}

export function pngChunk(name: string, payload: Uint8Array): Buffer {
	const named = Buffer.concat([Buffer.from(name, "latin1"), payload]);
	const chunk = Buffer.alloc(named.length + 8);
	chunk.writeUInt32BE(payload.length, 0);
	named.copy(chunk, 4);
	chunk.writeUInt32BE(Bun.hash.crc32(named), named.length + 4);
	return chunk;
}

export function pngOf(width: number, height: number, colourAt: (column: number, row: number) => number[], chunks: Buffer[]): PictureBytes {
	const header = Buffer.from([0, 0, 0, width, 0, 0, 0, height, 8, 2, 0, 0, 0]);
	const rows = Array.from({ length: height }, (_, row) => [0, ...Array.from({ length: width }, (_, column) => colourAt(column, row)).flat()]);
	return new Uint8Array(Buffer.concat([
		Buffer.from("\x89PNG\r\n\x1a\n", "latin1"),
		pngChunk("IHDR", header),
		...chunks,
		pngChunk("IDAT", deflateSync(Buffer.from(rows.flat()))),
		pngChunk("IEND", Buffer.alloc(0)),
	]));
}

export function pngWith(...chunks: Buffer[]): PictureBytes {
	return pngOf(32, 16, (column, row) => [column * 8, row * 16, 10], chunks);
}

export function webpChunk(name: string, payload: Uint8Array): Buffer {
	const header = Buffer.alloc(8);
	header.write(name, "latin1");
	header.writeUInt32LE(payload.length, 4);
	return Buffer.concat([header, payload, Buffer.alloc(payload.length % 2)]);
}

const webpFlags: Record<string, number> = { ICCP: 0x20, EXIF: 0x08, "XMP ": 0x04 };

export function webpWith(...chunks: Buffer[]): PictureBytes {
	const flags = chunks.reduce((declared, chunk) => declared | (webpFlags[chunk.toString("latin1", 0, 4)] ?? 0), 0);
	const extendedHeader = webpChunk("VP8X", Buffer.from([flags, 0, 0, 0, 0, 0, 0, 0, 0, 0]));
	return riff([extendedHeader, Buffer.from(onePixelWebP.subarray(12)), ...chunks]);
}

export function riff(chunks: Buffer[]): PictureBytes {
	const picture = Buffer.concat([Buffer.from("RIFF\0\0\0\0WEBP", "latin1"), ...chunks]);
	picture.writeUInt32LE(picture.length - 8, 4);
	return new Uint8Array(picture);
}

export function gifExtension(label: number, ...blocks: Buffer[]): Buffer {
	return Buffer.concat([Buffer.from([0x21, label]), ...blocks.flatMap((block) => [Buffer.from([block.length]), block]), Buffer.from([0])]);
}

export function gifWith(...extensions: Buffer[]): PictureBytes {
	const animation = ffmpegOutput(["-f", "lavfi", "-i", "testsrc=size=32x16:rate=2", "-frames:v", "2", "-bitexact", "-f", "gif", "-"]);
	const endOfColourTable = 13 + 3 * 2 ** (((animation[10] ?? 0) & 0x07) + 1);
	return spliced(animation, endOfColourTable, extensions);
}

export function orientationTIFF(orientation: number, whatElseItSays: Uint8Array = Buffer.alloc(0)): Buffer {
	const directory = Buffer.from([0x4d, 0x4d, 0, 0x2a, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, orientation, 0, 0, 0, 0, 0, 0]);
	return Buffer.concat([directory, whatElseItSays]);
}

export function exifSegment(orientation: number): Buffer {
	return jpegSegment(0xe1, Buffer.concat([Buffer.from("Exif\0\0", "latin1"), orientationTIFF(orientation)]));
}

function spliced(bytes: PictureBytes, offset: number, inserted: Buffer[]): PictureBytes {
	return new Uint8Array(Buffer.concat([bytes.subarray(0, offset), ...inserted, bytes.subarray(offset)]));
}
