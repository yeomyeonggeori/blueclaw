import { bigEndianAt, bigEndianBytes, littleEndianAt, textAt, type PictureBytes } from "./part.ts";

export const exifIdentifier = "Exif\0\0";
export const uprightOrientation = 1;

const orientationTag = 0x0112;

export function orientationNamedIn(tiff: PictureBytes): number {
	const numberAt = textAt(tiff, 0, 2) === "II" ? littleEndianAt : bigEndianAt;
	const directory = numberAt(tiff, 4, 4);
	const entryCount = numberAt(tiff, directory, 2);
	for (let index = 0; index < entryCount; index += 1) {
		const entry = directory + 2 + index * 12;
		if (numberAt(tiff, entry, 2) !== orientationTag) continue;
		const orientation = numberAt(tiff, entry + 8, 2);
		return orientation >= 1 && orientation <= 8 ? orientation : uprightOrientation;
	}
	return uprightOrientation;
}

export function tiffNaming(orientation: number): PictureBytes {
	const bigEndianHeader = [0x4d, 0x4d, 0, 0x2a, 0, 0, 0, 8];
	const onlyEntry = [...bigEndianBytes(orientationTag, 2), 0, 3, 0, 0, 0, 1, 0, orientation, 0, 0];
	return new Uint8Array([...bigEndianHeader, 0, 1, ...onlyEntry, 0, 0, 0, 0]);
}
