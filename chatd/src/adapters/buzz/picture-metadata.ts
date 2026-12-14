type PictureBytes = Uint8Array<ArrayBuffer>;

export type PictureType = "image/jpeg" | "image/png" | "image/webp";

export type StrippedPicture = { bytes: PictureBytes; removed: string[] };

type PicturePart = { name: string; bytes: PictureBytes; payload: PictureBytes; isRendered: boolean };

const uprightOrientation = 1;

export function pictureTypeOf(bytes: Uint8Array): PictureType | undefined {
	if (bytes[0] === 0xff && bytes[1] === 0xd8) return "image/jpeg";
	if (textAt(bytes, 0, 8) === "\x89PNG\r\n\x1a\n") return "image/png";
	if (textAt(bytes, 0, 4) === "RIFF" && textAt(bytes, 8, 4) === "WEBP") return "image/webp";
	return undefined;
}

export function withoutPictureMetadata(bytes: PictureBytes): StrippedPicture {
	const parts = partsOf(bytes);
	const removed = (parts ?? []).filter((part) => !part.isRendered).map((part) => part.name);
	if (!parts || removed.length === 0) return { bytes, removed: [] };
	const kept = joined(parts.filter((part) => part.isRendered).map((part) => part.bytes));
	return { bytes: pictureTypeOf(bytes) === "image/webp" ? withWebPHeaderOf(kept) : kept, removed };
}

export function pictureOrientationOf(bytes: PictureBytes): number {
	for (const { name, payload } of partsOf(bytes) ?? []) {
		if (name === "eXIf") return orientationInTIFF(payload);
		if (name !== "APP1" && name !== "EXIF") continue;
		if (textAt(payload, 0, 6) === "Exif\0\0") return orientationInTIFF(payload.subarray(6));
		if (name === "EXIF") return orientationInTIFF(payload);
	}
	return uprightOrientation;
}

function partsOf(bytes: PictureBytes): PicturePart[] | undefined {
	const pictureType = pictureTypeOf(bytes);
	if (pictureType === "image/jpeg") return jpegPartsOf(bytes);
	if (pictureType === "image/png") return pngPartsOf(bytes);
	if (pictureType === "image/webp") return webpPartsOf(bytes);
	return undefined;
}

const jpegMarker = {
	prefix: 0xff,
	endOfImage: 0xd9,
	startOfScan: 0xda,
	firstApplication: 0xe0,
	colourProfile: 0xe2,
	adobe: 0xee,
	lastApplication: 0xef,
	comment: 0xfe,
};

function jpegPartsOf(bytes: PictureBytes): PicturePart[] | undefined {
	const view = viewOf(bytes);
	const parts: PicturePart[] = [partOf("SOI", bytes.subarray(0, 2), 2, true)];
	let offset = 2;
	while (offset + 4 <= bytes.length || bytes[offset + 1] === jpegMarker.endOfImage) {
		if (bytes[offset] !== jpegMarker.prefix) return undefined;
		const marker = view.getUint8(offset + 1);
		if (marker === jpegMarker.prefix) {
			offset += 1;
			continue;
		}
		if (marker === jpegMarker.endOfImage) return [...parts, ...jpegEndingOf(bytes, offset + 2)];
		const segmentEnd = offset + 2 + view.getUint16(offset + 2);
		if (segmentEnd < offset + 4 || segmentEnd > bytes.length) return undefined;
		const end = marker === jpegMarker.startOfScan ? endOfScan(bytes, segmentEnd) : segmentEnd;
		parts.push(jpegSegmentOf(marker, bytes.subarray(offset, end)));
		offset = end;
	}
	return undefined;
}

function jpegEndingOf(bytes: PictureBytes, end: number): PicturePart[] {
	const endOfImage = partOf("EOI", bytes.subarray(end - 2, end), 2, true);
	if (end === bytes.length) return [endOfImage];
	return [endOfImage, partOf("after EOI", bytes.subarray(end), 0, false)];
}

function endOfScan(bytes: PictureBytes, start: number): number {
	let offset = bytes.indexOf(jpegMarker.prefix, start);
	while (offset !== -1 && isInsideScan(bytes[offset + 1])) offset = bytes.indexOf(jpegMarker.prefix, offset + 1);
	return offset === -1 ? bytes.length : offset;
}

function isInsideScan(marker: number | undefined): boolean {
	return marker === 0x00 || (marker !== undefined && marker >= 0xd0 && marker <= 0xd7);
}

function jpegSegmentOf(marker: number, segment: PictureBytes): PicturePart {
	const payload = segment.subarray(4);
	return partOf(jpegSegmentName(marker, payload), segment, 4, isRenderedJPEGSegment(marker, payload));
}

function jpegSegmentName(marker: number, payload: PictureBytes): string {
	if (marker === jpegMarker.comment) return "COM";
	if (marker === jpegMarker.colourProfile && textAt(payload, 0, 12) === "ICC_PROFILE\0") return "ICC_PROFILE";
	if (marker >= jpegMarker.firstApplication && marker <= jpegMarker.lastApplication) {
		return `APP${marker - jpegMarker.firstApplication}`;
	}
	return `0x${marker.toString(16)}`;
}

function isRenderedJPEGSegment(marker: number, payload: PictureBytes): boolean {
	if (marker === jpegMarker.firstApplication) return isCanonicalJFIF(payload);
	if (marker === jpegMarker.adobe) return payload.length === 12 && textAt(payload, 0, 5) === "Adobe";
	return marker !== jpegMarker.comment && !(marker > jpegMarker.firstApplication && marker <= jpegMarker.lastApplication);
}

function isCanonicalJFIF(payload: PictureBytes): boolean {
	const [thumbnailWidth = 0, thumbnailHeight = 0] = payload.subarray(12, 14);
	return textAt(payload, 0, 5) === "JFIF\0" && payload.length === 14 + 3 * thumbnailWidth * thumbnailHeight;
}

const renderedPNGChunks = new Set([
	"cHRM", "gAMA", "sBIT", "sRGB", "bKGD", "hIST", "tRNS", "sPLT", "acTL", "fcTL", "fdAT",
]);
const snapshotKeywords = ["buzz_agent_snapshot\0", "buzz_team_snapshot\0"];

function pngPartsOf(bytes: PictureBytes): PicturePart[] | undefined {
	const view = viewOf(bytes);
	const parts: PicturePart[] = [partOf("signature", bytes.subarray(0, 8), 8, true)];
	let hasSnapshot = false;
	let offset = 8;
	while (offset < bytes.length) {
		if (offset + 12 > bytes.length) return undefined;
		const end = offset + 12 + view.getUint32(offset);
		if (end > bytes.length) return undefined;
		const name = textAt(bytes, offset + 4, 4);
		const isSnapshot: boolean = !hasSnapshot && name === "tEXt" && isSnapshotText(bytes.subarray(offset + 8, end - 4));
		hasSnapshot ||= isSnapshot;
		parts.push({
			name,
			bytes: bytes.subarray(offset, end),
			payload: bytes.subarray(offset + 8, end - 4),
			isRendered: isSnapshot || isCriticalPNGChunk(name) || renderedPNGChunks.has(name),
		});
		offset = end;
	}
	return parts;
}

function isSnapshotText(payload: PictureBytes): boolean {
	return snapshotKeywords.some((keyword) => textAt(payload, 0, keyword.length) === keyword);
}

function isCriticalPNGChunk(name: string): boolean {
	return /^[A-Z]/.test(name);
}

const riffHeaderLength = 12;
const renderedWebPChunks = new Set(["VP8 ", "VP8L", "VP8X", "ALPH", "ANIM", "ANMF"]);
const webpMetadataFlags = 0x20 | 0x08 | 0x04;

function webpPartsOf(bytes: PictureBytes): PicturePart[] | undefined {
	const view = viewOf(bytes);
	const parts: PicturePart[] = [partOf("RIFF", bytes.subarray(0, riffHeaderLength), riffHeaderLength, true)];
	let offset = riffHeaderLength;
	while (offset < bytes.length) {
		if (offset + 8 > bytes.length) return undefined;
		const size = view.getUint32(offset + 4, true);
		const end = offset + 8 + size + (size % 2);
		if (end > bytes.length) return undefined;
		const name = textAt(bytes, offset, 4);
		parts.push(partOf(name, bytes.subarray(offset, end), 8, renderedWebPChunks.has(name)));
		offset = end;
	}
	return parts;
}

function withWebPHeaderOf(kept: PictureBytes): PictureBytes {
	const view = viewOf(kept);
	view.setUint32(4, kept.length - 8, true);
	const flagsOffset = riffHeaderLength + 8;
	if (textAt(kept, riffHeaderLength, 4) === "VP8X") {
		view.setUint8(flagsOffset, view.getUint8(flagsOffset) & ~webpMetadataFlags);
	}
	return kept;
}

const orientationTag = 0x0112;

function orientationInTIFF(tiff: PictureBytes): number {
	const byteOrder = textAt(tiff, 0, 2);
	if (tiff.length < 8 || (byteOrder !== "II" && byteOrder !== "MM")) return uprightOrientation;
	const view = viewOf(tiff);
	const isLittleEndian = byteOrder === "II";
	const directory = view.getUint32(4, isLittleEndian);
	if (directory + 2 > tiff.length) return uprightOrientation;
	const entryCount = view.getUint16(directory, isLittleEndian);
	for (let index = 0; index < entryCount; index += 1) {
		const entry = directory + 2 + index * 12;
		if (entry + 12 > tiff.length) return uprightOrientation;
		if (view.getUint16(entry, isLittleEndian) !== orientationTag) continue;
		const orientation = view.getUint16(entry + 8, isLittleEndian);
		return orientation >= 1 && orientation <= 8 ? orientation : uprightOrientation;
	}
	return uprightOrientation;
}

function partOf(name: string, bytes: PictureBytes, headerLength: number, isRendered: boolean): PicturePart {
	return { name, bytes, payload: bytes.subarray(headerLength), isRendered };
}

function viewOf(bytes: PictureBytes): DataView {
	return new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
}

function textAt(bytes: Uint8Array, offset: number, length: number): string {
	return String.fromCharCode(...bytes.subarray(offset, offset + length));
}

function joined(parts: PictureBytes[]): PictureBytes {
	const result = new Uint8Array(parts.reduce((length, part) => length + part.length, 0));
	let offset = 0;
	for (const part of parts) {
		result.set(part, offset);
		offset += part.length;
	}
	return result;
}
