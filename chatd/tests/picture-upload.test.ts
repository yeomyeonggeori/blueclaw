import { afterAll, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import { join } from "node:path";
import { buildMessageBody } from "../src/adapters/buzz/user-session.ts";
import { AttachmentRefused } from "../src/outgoing-attachment.ts";
import { createBuzzPersonalGateway } from "../src/personal/buzz.ts";
import { withoutPictureMetadata } from "../src/picture/metadata.ts";
import {
	exifSegment, ffmpegOutput, gifExtension, gifWith, jpegSegment, jpegWith, orientationTIFF, pictureSizeOf, pixelsOf, pngChunk, pngOf, pngWith,
	riff, webpChunk, webpWith,
	type PictureBytes,
} from "./fixtures/tagged-pictures.ts";

const ffmpegWritesWebP = Bun.spawnSync(["ffmpeg", "-hide_banner", "-encoders"]).stdout.includes(" libwebp ");
const userSecretHex = "11".repeat(32);
const text = Buffer.from("Software\0a plotting library", "latin1");

let server: ReturnType<typeof Bun.serve>;
let relayURL = "";
let kept: PictureBytes[] = [];
let served: PictureBytes = new Uint8Array();

// block/buzz crates/buzz-media/src/validation.rs, validate_image_metadata_free
const refusedNames = {
	jpeg: [0xe1, 0xe2, 0xed, 0xfe],
	png: ["tEXt", "zTXt", "iTXt", "eXIf", "iCCP", "pHYs", "tIME"],
	webp: ["EXIF", "XMP ", "ICCP"],
	gif: [0xfe],
};

function carriesMetadata(bytes: Buffer): boolean {
	if (bytes[0] === 0xff) return refusedNames.jpeg.some((marker) => bytes.includes(Buffer.from([0xff, marker])));
	if (bytes[0] === 0x89) return refusedNames.png.some((name) => bytes.includes(name));
	if (bytes.toString("latin1", 0, 3) === "GIF") return refusedNames.gif.some((label) => bytes.includes(Buffer.from([0x21, label])));
	return refusedNames.webp.some((name) => bytes.includes(name)) || (bytes.toString("latin1", 12, 16) === "VP8X" && bytes[20] !== 0);
}

function digestOf(bytes: Uint8Array): string {
	return new Bun.CryptoHasher("sha256").update(bytes).digest("hex");
}

async function answerUpload(request: Request): Promise<Response> {
	const bytes = new Uint8Array(await request.arrayBuffer());
	if (request.headers.get("x-sha-256") !== digestOf(bytes)) return new Response("digest mismatch", { status: 400 });
	if (carriesMetadata(Buffer.from(bytes))) return new Response("file contains forbidden metadata", { status: 422 });
	kept.push(bytes);
	return Response.json({ url: `http://127.0.0.1:${server.port}/${digestOf(bytes)}` });
}

beforeAll(() => {
	server = Bun.serve({
		port: 0,
		hostname: "127.0.0.1",
		fetch(request) {
			if (request.method === "PUT") return answerUpload(request);
			return new Response(served, { status: 206, headers: { "content-range": `bytes 0-${served.length - 1}/${served.length}` } });
		},
	});
	relayURL = `ws://127.0.0.1:${server.port}`;
});

beforeEach(() => {
	kept = [];
});

afterAll(() => {
	server.stop(true);
});

async function sentAsTheAgent(filename: string, contentType: string, bytes: PictureBytes) {
	const built = await buildMessageBody({
		relayURL,
		userSecretHex,
		message: "",
		attachments: [{ filename, contentType, contentBase64: Buffer.from(bytes).toString("base64") }],
	});
	const [sent] = kept;
	if (!sent) throw new Error("the store kept nothing");
	return { built, sent };
}

describe.each<[string, string, PictureBytes]>([
	["chart.png", "image/png", pngWith(pngChunk("tEXt", text), pngChunk("pHYs", Buffer.alloc(9)))],
	["photo.jpg", "image/jpeg", jpegWith(exifSegment(1), jpegSegment(0xfe, text))],
	["drawing.webp", "image/webp", webpWith(webpChunk("XMP ", text))],
	["dance.gif", "image/gif", gifWith(gifExtension(0xfe, text))],
])("%s carrying metadata the store refuses", (filename, contentType, picture) => {
	test("is sent in a message without it, described as the bytes that were sent", async () => {
		const { built, sent } = await sentAsTheAgent(filename, contentType, picture);

		expect(built.mediaTags).toEqual([[
			"imeta",
			`url http://127.0.0.1:${server.port}/${digestOf(sent)}`,
			`m ${contentType}`,
			`x ${digestOf(sent)}`,
			`size ${sent.length}`,
			`filename ${filename}`,
		]]);
		expect(pixelsOf(sent)).toEqual(pixelsOf(picture));
	});

	test("is kept without it when the host hands it over by address", async () => {
		served = picture;

		const media = await createBuzzPersonalGateway({ signingSecretHex: userSecretHex } as never, { relayURL })
			.uploadMediaAsTheAgent({ url: `http://127.0.0.1:${server.port}/source`, contentType });

		const [sent = new Uint8Array()] = kept;
		expect(media).toEqual({
			address: `http://127.0.0.1:${server.port}/${digestOf(sent)}`,
			digest: digestOf(sent),
			sourceDigest: digestOf(picture),
			sizeBytes: sent.length,
			contentType,
		});
	});
});

describe("a phone's HEIC photo the host hands over by address", () => {
	test.each([
		["phone-photo.heic", "1280x960"],
		["sideways-photo.heic", "16x32"],
	])("%s is kept as an upright JPEG without its metadata", async (filename, uprightSize) => {
		served = await Bun.file(join(import.meta.dir, "fixtures", filename)).bytes();

		const media = await createBuzzPersonalGateway({ signingSecretHex: userSecretHex } as never, { relayURL })
			.uploadMediaAsTheAgent({ url: `http://127.0.0.1:${server.port}/source`, contentType: "image/heic" });

		const [sent = new Uint8Array()] = kept;
		expect(media).toMatchObject({ digest: digestOf(sent), sourceDigest: digestOf(served), sizeBytes: sent.length, contentType: "image/jpeg" });
		expect(pictureSizeOf(sent)).toBe(uprightSize);
		expect(withoutPictureMetadata(sent).removed).toEqual([]);
	});
});

const uprightPixelsOfA3x2: Record<number, [number, number][]> = {
	2: [[2, 0], [1, 0], [0, 0], [2, 1], [1, 1], [0, 1]],
	3: [[2, 1], [1, 1], [0, 1], [2, 0], [1, 0], [0, 0]],
	4: [[0, 1], [1, 1], [2, 1], [0, 0], [1, 0], [2, 0]],
	5: [[0, 0], [0, 1], [1, 0], [1, 1], [2, 0], [2, 1]],
	6: [[0, 1], [0, 0], [1, 1], [1, 0], [2, 1], [2, 0]],
	7: [[2, 1], [2, 0], [1, 1], [1, 0], [0, 1], [0, 0]],
	8: [[2, 0], [2, 1], [1, 0], [1, 1], [0, 0], [0, 1]],
};

function colourOf(column: number, row: number): number[] {
	return [40 + column * 80, 60 + row * 120, 10];
}

describe("a picture that names its orientation", () => {
	test.each(Object.entries(uprightPixelsOfA3x2))("%s is turned upright before the name is dropped", async (orientation, pixels) => {
		const { sent } = await sentAsTheAgent("turned.png", "image/png", pngOf(3, 2, colourOf, [pngChunk("eXIf", orientationTIFF(Number(orientation)))]));

		expect([...pixelsOf(sent)]).toEqual(pixels.flatMap(([column, row]) => colourOf(column, row)));
	});

	test("as a phone's JPEG does is stood up", async () => {
		const { sent } = await sentAsTheAgent("portrait.jpg", "image/jpeg", jpegWith(exifSegment(6)));

		expect(pictureSizeOf(sent)).toBe("16x32");
	});

	test.skipIf(!ffmpegWritesWebP)("as a WebP does is stood up where ffmpeg writes WebP", async () => {
		const pixels = Buffer.from(ffmpegOutput(["-f", "lavfi", "-i", "testsrc=size=32x16", "-frames:v", "1", "-f", "webp", "-"]).subarray(12));
		const extendedHeader = webpChunk("VP8X", Buffer.from([0x08, 0, 0, 0, 31, 0, 0, 15, 0, 0]));

		const { sent } = await sentAsTheAgent("sideways.webp", "image/webp", riff([extendedHeader, pixels, webpChunk("EXIF", orientationTIFF(6))]));

		expect(pictureSizeOf(sent)).toBe("16x32");
	});

	test("and that ffmpeg cannot read is left for the store to refuse", async () => {
		const unreadable = jpegWith(exifSegment(6)).slice(0, 60);

		await expect(sentAsTheAgent("broken.jpg", "image/jpeg", unreadable)).rejects.toBeInstanceOf(AttachmentRefused);
	});
});
