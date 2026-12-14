import { exifIdentifier } from "./exif.ts";
import { bytesOfText, joined, littleEndianAt, textAt, type PictureContainer } from "./part.ts";

const riffHeaderLength = 12;
const chunkHeaderLength = 8;
const drawnChunks = new Set(["VP8 ", "VP8L", "VP8X", "ALPH", "ANIM", "ANMF"]);
const declaredChunkFlags: [string, number][] = [["ICCP", 0x20], ["EXIF", 0x08], ["XMP ", 0x04]];

export const webp: PictureContainer = {
	type: "image/webp",
	opens: (bytes) => textAt(bytes, 0, 4) === "RIFF" && textAt(bytes, 8, 4) === "WEBP",
	partAt(bytes, offset) {
		if (offset === 0) return { name: "RIFF", length: riffHeaderLength, carries: "drawing" };
		const name = textAt(bytes, offset, 4);
		const payloadLength = littleEndianAt(bytes, offset + 4, 4);
		const length = chunkHeaderLength + payloadLength + (payloadLength % 2);
		const part = { name, length, endsThePicture: offset + length >= chunkHeaderLength + littleEndianAt(bytes, 4, 4) };
		if (name === "EXIF") {
			const isIdentified = textAt(bytes, offset + chunkHeaderLength, exifIdentifier.length) === exifIdentifier;
			return { ...part, carries: "exif", tiffAt: chunkHeaderLength + (isIdentified ? exifIdentifier.length : 0) };
		}
		if (name === "ICCP") return { ...part, carries: "colour profile" };
		return { ...part, carries: drawnChunks.has(name) ? "drawing" : "metadata" };
	},
	exifPartOf: (tiff) => joined([bytesOfText("EXIF"), new Uint8Array([tiff.length, 0, 0, 0]), tiff]),
	sealed(picture, partNames) {
		const view = new DataView(picture.buffer);
		view.setUint32(4, picture.length - chunkHeaderLength, true);
		if (partNames[1] !== "VP8X") return picture;
		const flagsOffset = riffHeaderLength + chunkHeaderLength;
		const flags = declaredChunkFlags.reduce(
			(declared, [name, flag]) => (partNames.includes(name) ? declared | flag : declared & ~flag),
			view.getUint8(flagsOffset),
		);
		view.setUint8(flagsOffset, flags);
		return picture;
	},
};
