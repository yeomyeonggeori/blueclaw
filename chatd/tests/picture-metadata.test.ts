import { describe, expect, test } from "bun:test";
import { pictureOrientationOf, withoutPictureMetadata, withoutPrivateMetadata } from "../src/picture/metadata.ts";
import {
	exifSegment, gifExtension, gifWith, jpegSegment, jpegWith, latitudeOfThePhonePhoto, orientationTIFF, pixelsOf, plainJPEG, pngChunk,
	pngWith, riff, sidewaysPhonePhoto, webpChunk, webpWith,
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

		expect(stripped.removed).toEqual(["APP1", "ICC_PROFILE", "APP2", "COM", "after the end"]);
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

	test("a GIF loses comments, XMP, plain text and whatever follows its end, and keeps its frames, its colours and its loop", () => {
		const tagged = gifWith(
			gifExtension(0xfe, text),
			gifExtension(0x01, text),
			gifExtension(0xff, Buffer.from("XMP DataXMP"), text),
			gifExtension(0xff, Buffer.from("NETSCAPE2.0"), Buffer.from([1, 0, 0]), text),
		);

		const stripped = withoutPictureMetadata(new Uint8Array(Buffer.concat([tagged, text])));

		expect(stripped.removed).toEqual(["extension 0xfe", "extension 0x1", "XMP DataXMP", "NETSCAPE2.0", "after the end"]);
		expect(stripped.bytes).toEqual(gifWith());
	});

	test("the pixels stay as they were", () => {
		expect(pixelsOf(withoutPictureMetadata(jpegWith(exifSegment(1))).bytes)).toEqual(pixelsOf(plainJPEG()));
		expect(pixelsOf(withoutPictureMetadata(pngWith(pngChunk("tEXt", text))).bytes)).toEqual(pixelsOf(pngWith()));
	});

	test.each<[string, PictureBytes]>([
		["a clean JPEG", plainJPEG()],
		["a clean PNG", pngWith()],
		["a clean GIF", gifWith()],
		["a file that is no picture", new Uint8Array([1, 2, 3, 4, 5])],
		["an empty file", new Uint8Array()],
	])("%s is the same file", (_, bytes) => {
		expect(withoutPictureMetadata(bytes).bytes).toBe(bytes);
	});
});

describe("a picture cut short", () => {
	test("loses what it names before the cut and keeps the rest of its pixels", () => {
		expect(withoutPictureMetadata(jpegWith(exifSegment(1)).slice(0, -40)).bytes).toEqual(plainJPEG().slice(0, -40));
		expect(withoutPictureMetadata(pngWith(pngChunk("tEXt", text)).slice(0, -20)).bytes).toEqual(pngWith().slice(0, -20));
	});

	test("in the middle of its metadata loses that too", () => {
		expect(withoutPictureMetadata(webpWith(webpChunk("XMP ", text)).slice(0, -5)).removed).toEqual(["XMP "]);
	});
});

describe("a picture without what says where and with what it was taken", () => {
	test("is a phone's photo that still stands upright in its own colours", () => {
		const { bytes, removed } = withoutPrivateMetadata(sidewaysPhonePhoto());

		expect(removed).toEqual(["APP1", "APP13"]);
		expect(pictureOrientationOf(bytes)).toBe(6);
		expect(Buffer.from(bytes).includes("ICC_PROFILE")).toBe(true);
		expect(withoutPictureMetadata(bytes).bytes).toEqual(withoutPictureMetadata(sidewaysPhonePhoto()).bytes);
		expect(Buffer.from(sidewaysPhonePhoto()).includes(latitudeOfThePhonePhoto)).toBe(true);
		expect(Buffer.from(bytes).includes(latitudeOfThePhonePhoto)).toBe(false);
		expect(withoutPrivateMetadata(bytes).bytes).toEqual(bytes);
	});

	test.each<[string, PictureBytes, PictureBytes]>([
		["PNG", pngWith(pngChunk("tEXt", text), pngChunk("eXIf", orientationTIFF(6, text))), pngWith(pngChunk("eXIf", orientationTIFF(6)))],
		["WebP", webpWith(webpChunk("EXIF", orientationTIFF(6, text)), webpChunk("XMP ", text)), webpWith(webpChunk("EXIF", orientationTIFF(6)))],
	])("is a %s whose EXIF names the orientation and nothing else", (_, picture, expected) => {
		expect(withoutPrivateMetadata(picture).bytes).toEqual(expected);
		expect(withoutPrivateMetadata(expected).bytes).toEqual(expected);
	});

	test("names no orientation when it was upright already", () => {
		expect(withoutPrivateMetadata(jpegWith(exifSegment(1))).bytes).toEqual(plainJPEG());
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
