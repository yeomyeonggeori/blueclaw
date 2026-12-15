import { textAt, type PictureBytes, type PictureContainer } from "./part.ts";

const block = { extension: 0x21, image: 0x2c, trailer: 0x3b };
const extension = { graphicControl: 0xf9, application: 0xff };
const headerLength = 13;
const imageDescriptorLength = 10;
const loopingApplications = ["NETSCAPE2.0", "ANIMEXTS1.0"];
const loopingExtensionLength = 19;

export const gif: PictureContainer = {
	type: "image/gif",
	opens: (bytes) => ["GIF87a", "GIF89a"].includes(textAt(bytes, 0, 6)),
	partAt(bytes, offset) {
		if (offset === 0) return { name: "header", length: headerLength + colourTableLength(bytes[10]), carries: "drawing" };
		if (bytes[offset] === block.trailer) return { name: "trailer", length: 1, carries: "drawing", endsThePicture: true };
		if (bytes[offset] === block.image) {
			const pixels = offset + imageDescriptorLength + colourTableLength(bytes[offset + 9]) + 1;
			return { name: "image", length: endOfSubBlocks(bytes, pixels) - offset, carries: "drawing" };
		}
		if (bytes[offset] !== block.extension) return undefined;
		const length = endOfSubBlocks(bytes, offset + 2) - offset;
		return { name: nameOfExtension(bytes, offset), length, carries: isDrawn(bytes, offset, length) ? "drawing" : "metadata" };
	},
};

function colourTableLength(packedFields = 0): number {
	const hasColourTable = (packedFields & 0x80) !== 0;
	return hasColourTable ? 3 * 2 ** ((packedFields & 0x07) + 1) : 0;
}

function endOfSubBlocks(bytes: PictureBytes, start: number): number {
	let offset = start;
	for (let size = bytes[offset]; size; size = bytes[offset]) offset += size + 1;
	return offset + 1;
}

function isDrawn(bytes: PictureBytes, offset: number, length: number): boolean {
	const label = bytes[offset + 1];
	if (label === extension.graphicControl) return true;
	return label === extension.application && length === loopingExtensionLength && bytes[offset + 14] === 3
		&& loopingApplications.includes(textAt(bytes, offset + 3, 11));
}

function nameOfExtension(bytes: PictureBytes, offset: number): string {
	const label = bytes[offset + 1];
	return label === extension.application ? textAt(bytes, offset + 3, 11) : `extension 0x${label?.toString(16)}`;
}
