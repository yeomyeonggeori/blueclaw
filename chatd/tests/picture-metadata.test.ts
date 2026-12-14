import { describe, expect, test } from "bun:test";
import { pictureOrientationOf, withoutPictureMetadata } from "../src/adapters/buzz/picture-metadata.ts";
import {
	exifSegment, jpegSegment, jpegWith, orientationTIFF, pixelsOf, plainJPEG, pngChunk, pngWith, riff, webpChunk, webpWith,
	type PictureBytes,
} from "./fixtures/tagged-pictures.ts";

const text = Buffer.from("taken at the office");

describe("a picture without its metadata", () => {
	test("a JPEG loses EXIF, its colour profile, comments and whatever follows its end", () => {
		const tagged = jpegWith(
			exifSegment(1),
			jpegSegment(0xe2, Buffer.concat([Buffer.from("ICC_PROFILE\0\x01\x01", "latin1"), text])),
			jpegSegment(0xe2, Buffer.concat([Buffer.from("MPF\0", "latin1"), text])),
			jpegSegment(0xfe, text),
		);
		const withASecondPicture = new Uint8Array(Buffer.concat([tagged, plainJPEG()]));

		const stripped = withoutPictureMetadata(withASecondPicture);

		expect(stripped.removed).toEqual(["APP1", "ICC_PROFILE", "APP2", "COM", "after EOI"]);
		expect(stripped.bytes).toEqual(plainJPEG());
	});

	test("a PNG loses its text, density, date and colour profile and keeps what draws it", () => {
		const drawn = pngChunk("gAMA", Buffer.from([0, 0, 0xb1, 0x8f]));
		const tagged = pngWith(
			drawn,
			pngChunk("iCCP", text),
			pngChunk("pHYs", Buffer.alloc(9)),
			pngChunk("tIME", Buffer.alloc(7)),
			pngChunk("tEXt", text),
			pngChunk("zTXt", text),
			pngChunk("iTXt", text),
			pngChunk("prVt", text),
		);

		const stripped = withoutPictureMetadata(tagged);

		expect(stripped.removed).toEqual(["iCCP", "pHYs", "tIME", "tEXt", "zTXt", "iTXt", "prVt"]);
		expect(stripped.bytes).toEqual(pngWith(drawn));
	});

	test("a PNG keeps the one Buzz snapshot it was made to carry", () => {
		const snapshot = pngChunk("tEXt", Buffer.from("buzz_agent_snapshot\0{}", "latin1"));

		expect(withoutPictureMetadata(pngWith(snapshot, snapshot)).bytes).toEqual(pngWith(snapshot));
	});

	test("a WebP loses EXIF, XMP and its colour profile and no longer declares them", () => {
		const stripped = withoutPictureMetadata(webpWith(webpChunk("ICCP", text), webpChunk("EXIF", text), webpChunk("XMP ", text)));

		expect(stripped.removed).toEqual(["ICCP", "EXIF", "XMP "]);
		expect(stripped.bytes).toEqual(riff([webpChunk("VP8X", Buffer.alloc(10)), Buffer.from(webpWith().subarray(30))]));
	});

	test("the pixels stay as they were", () => {
		expect(pixelsOf(withoutPictureMetadata(jpegWith(exifSegment(1))).bytes)).toEqual(pixelsOf(plainJPEG()));
		expect(pixelsOf(withoutPictureMetadata(pngWith(pngChunk("tEXt", text))).bytes)).toEqual(pixelsOf(pngWith()));
	});

	test.each<[string, PictureBytes]>([
		["a clean JPEG", plainJPEG()],
		["a clean PNG", pngWith()],
		["a JPEG cut short", jpegWith(exifSegment(1)).slice(0, -40)],
		["a PNG cut short", pngWith(pngChunk("tEXt", text)).slice(0, -5)],
		["a WebP cut short", webpWith(webpChunk("EXIF", text)).slice(0, -5)],
		["a file that is no picture", new Uint8Array([1, 2, 3, 4, 5])],
		["an empty file", new Uint8Array()],
	])("%s is the same file", (_, bytes) => {
		expect(withoutPictureMetadata(bytes).bytes).toBe(bytes);
	});
});

describe("the orientation a picture names", () => {
	test.each<[string, PictureBytes]>([
		["a JPEG", jpegWith(exifSegment(6))],
		["a PNG", pngWith(pngChunk("eXIf", orientationTIFF(6)))],
		["a WebP", webpWith(webpChunk("EXIF", orientationTIFF(6)))],
	])("is read from %s", (_, bytes) => {
		expect(pictureOrientationOf(bytes)).toBe(6);
	});

	test("is upright when nothing names one", () => {
		expect(pictureOrientationOf(plainJPEG())).toBe(1);
	});
});
