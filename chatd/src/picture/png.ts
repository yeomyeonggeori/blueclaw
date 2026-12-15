import { bigEndianAt, bigEndianBytes, bytesOfText, joined, textAt, type PictureBytes, type PictureContainer, type PicturePart } from "./part.ts";

const signature = "\x89PNG\r\n\x1a\n";
const payloadOffset = 8;
const lengthAroundPayload = 12;
const drawnAncillaryChunks = new Set(["cHRM", "gAMA", "sBIT", "sRGB", "bKGD", "hIST", "tRNS", "sPLT", "acTL", "fcTL", "fdAT"]);
const colourProfileChunks = new Set(["iCCP", "cICP"]);
const snapshot = "Buzz snapshot";
const snapshotKeywords = ["buzz_agent_snapshot\0", "buzz_team_snapshot\0"];

export const png: PictureContainer = {
	type: "image/png",
	opens: (bytes) => textAt(bytes, 0, signature.length) === signature,
	partAt(bytes, offset, partsBefore) {
		if (offset === 0) return { name: "signature", length: signature.length, carries: "drawing" };
		const name = textAt(bytes, offset + 4, 4);
		const length = lengthAroundPayload + bigEndianAt(bytes, offset, 4);
		if (name === "eXIf") return { name, length, carries: "exif", tiffAt: payloadOffset };
		if (name === "tEXt" && isFirstSnapshot(bytes, offset + payloadOffset, partsBefore)) return { name: snapshot, length, carries: "drawing" };
		return { name, length, carries: whatItCarries(name), endsThePicture: name === "IEND" };
	},
	exifPartOf(tiff) {
		const named = joined([bytesOfText("eXIf"), tiff]);
		return joined([bigEndianBytes(tiff.length, 4), named, bigEndianBytes(cyclicRedundancyCheck(named), 4)]);
	},
};

function whatItCarries(name: string): "drawing" | "colour profile" | "metadata" {
	const isCritical = /^[A-Z]/.test(name);
	if (isCritical || drawnAncillaryChunks.has(name)) return "drawing";
	return colourProfileChunks.has(name) ? "colour profile" : "metadata";
}

function isFirstSnapshot(bytes: PictureBytes, offset: number, partsBefore: readonly PicturePart[]): boolean {
	if (partsBefore.some((part) => part.name === snapshot)) return false;
	return snapshotKeywords.some((keyword) => textAt(bytes, offset, keyword.length) === keyword);
}

function cyclicRedundancyCheck(bytes: PictureBytes): number {
	let remainder = 0xffffffff;
	for (const byte of bytes) {
		remainder ^= byte;
		for (let bit = 0; bit < 8; bit += 1) remainder = (remainder >>> 1) ^ (remainder & 1 ? 0xedb88320 : 0);
	}
	return ~remainder >>> 0;
}
