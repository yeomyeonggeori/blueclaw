export type PictureBytes = Uint8Array<ArrayBuffer>;

export type PictureType = "image/jpeg" | "image/png" | "image/webp" | "image/gif";

export type PicturePart = { name: string; length: number; endsThePicture?: boolean } & (
	| { carries: "drawing" | "colour profile" | "metadata" }
	| { carries: "exif"; tiffAt: number }
);

export type PictureContainer = {
	type: PictureType;
	opens: (bytes: Uint8Array) => boolean;
	partAt: (bytes: PictureBytes, offset: number, partsBefore: readonly PicturePart[]) => PicturePart | undefined;
	exifPartOf?: (tiff: PictureBytes) => PictureBytes;
	sealed?: (picture: PictureBytes, partNames: readonly string[]) => PictureBytes;
};

export function bigEndianAt(bytes: Uint8Array, offset: number, byteCount: number): number {
	if (!(offset + byteCount <= bytes.length)) return NaN;
	return bytes.subarray(offset, offset + byteCount).reduce((number, byte) => number * 256 + byte, 0);
}

export function littleEndianAt(bytes: Uint8Array, offset: number, byteCount: number): number {
	if (!(offset + byteCount <= bytes.length)) return NaN;
	return bytes.subarray(offset, offset + byteCount).reduceRight((number, byte) => number * 256 + byte, 0);
}

export function textAt(bytes: Uint8Array, offset: number, length: number): string {
	return String.fromCharCode(...bytes.subarray(offset, offset + length));
}

export function bytesOfText(text: string): PictureBytes {
	return Uint8Array.from(text, (character) => character.charCodeAt(0));
}

export function bigEndianBytes(number: number, byteCount: number): PictureBytes {
	return Uint8Array.from({ length: byteCount }, (_, index) => number >>> (8 * (byteCount - 1 - index)));
}

export function joined(pieces: readonly PictureBytes[]): PictureBytes {
	const whole = new Uint8Array(pieces.reduce((length, piece) => length + piece.length, 0));
	let offset = 0;
	for (const piece of pieces) {
		whole.set(piece, offset);
		offset += piece.length;
	}
	return whole;
}
