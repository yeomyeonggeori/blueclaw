import { exifIdentifier } from "./exif.ts";
import { bigEndianAt, bigEndianBytes, bytesOfText, joined, textAt, type PictureBytes, type PictureContainer, type PicturePart } from "./part.ts";

const marker = {
	prefix: 0xff,
	firstRestart: 0xd0,
	lastRestart: 0xd7,
	startOfImage: 0xd8,
	endOfImage: 0xd9,
	startOfScan: 0xda,
	firstApplication: 0xe0,
	exif: 0xe1,
	colourProfile: 0xe2,
	adobe: 0xee,
	lastApplication: 0xef,
	comment: 0xfe,
};
const segmentHeaderLength = 4;
const colourProfileIdentifier = "ICC_PROFILE\0";

export const jpeg: PictureContainer = {
	type: "image/jpeg",
	opens: (bytes) => bytes[0] === marker.prefix && bytes[1] === marker.startOfImage,
	partAt(bytes, offset) {
		const kind = bytes[offset + 1];
		if (bytes[offset] !== marker.prefix || kind === undefined) return undefined;
		if (kind === marker.prefix) return { name: "fill", length: 1, carries: "drawing" };
		if (kind === marker.startOfImage || isRestart(kind)) return { name: nameOf(kind), length: 2, carries: "drawing" };
		if (kind === marker.endOfImage) return { name: "EOI", length: 2, carries: "drawing", endsThePicture: true };
		const segmentEnd = offset + 2 + bigEndianAt(bytes, offset + 2, 2);
		const end = kind === marker.startOfScan ? endOfScan(bytes, segmentEnd) : segmentEnd;
		return segmentOf(kind, bytes.subarray(offset + segmentHeaderLength, segmentEnd), end - offset);
	},
	exifPartOf(tiff) {
		const payload = joined([bytesOfText(exifIdentifier), tiff]);
		return joined([new Uint8Array([marker.prefix, marker.exif]), bigEndianBytes(payload.length + 2, 2), payload]);
	},
};

function segmentOf(kind: number, payload: PictureBytes, length: number): PicturePart {
	const name = nameOf(kind);
	if (kind === marker.exif && textAt(payload, 0, exifIdentifier.length) === exifIdentifier) {
		return { name, length, carries: "exif", tiffAt: segmentHeaderLength + exifIdentifier.length };
	}
	if (kind === marker.colourProfile && textAt(payload, 0, colourProfileIdentifier.length) === colourProfileIdentifier) {
		return { name: "ICC_PROFILE", length, carries: "colour profile" };
	}
	return { name, length, carries: isDrawn(kind, payload) ? "drawing" : "metadata" };
}

function isDrawn(kind: number, payload: PictureBytes): boolean {
	if (kind === marker.firstApplication) return isCanonicalJFIF(payload);
	if (kind === marker.adobe) return payload.length === 12 && textAt(payload, 0, 5) === "Adobe";
	return kind !== marker.comment && !isApplication(kind);
}

function isCanonicalJFIF(payload: PictureBytes): boolean {
	const [thumbnailWidth = 0, thumbnailHeight = 0] = payload.subarray(12, 14);
	return textAt(payload, 0, 5) === "JFIF\0" && payload.length === 14 + 3 * thumbnailWidth * thumbnailHeight;
}

function endOfScan(bytes: PictureBytes, start: number): number {
	let offset = bytes.indexOf(marker.prefix, start);
	while (offset !== -1 && isInsideScan(bytes[offset + 1])) offset = bytes.indexOf(marker.prefix, offset + 1);
	return offset === -1 ? bytes.length : offset;
}

function isInsideScan(kind: number | undefined): boolean {
	return kind === 0 || (kind !== undefined && isRestart(kind));
}

function isRestart(kind: number): boolean {
	return kind >= marker.firstRestart && kind <= marker.lastRestart;
}

function isApplication(kind: number): boolean {
	return kind >= marker.firstApplication && kind <= marker.lastApplication;
}

function nameOf(kind: number): string {
	if (kind === marker.comment) return "COM";
	return isApplication(kind) ? `APP${kind - marker.firstApplication}` : `0x${kind.toString(16)}`;
}
