import { orientationNamedIn, tiffNaming, uprightOrientation } from "./exif.ts";
import { gif } from "./gif.ts";
import { jpeg } from "./jpeg.ts";
import { joined, type PictureBytes, type PictureContainer, type PicturePart, type PictureType } from "./part.ts";
import { png } from "./png.ts";
import { webp } from "./webp.ts";

export type StrippedPicture = { bytes: PictureBytes; removed: string[] };

type ReadPart = PicturePart & { bytes: PictureBytes };

const containers: readonly PictureContainer[] = [jpeg, png, webp, gif];

export function pictureTypeOf(bytes: Uint8Array): PictureType | undefined {
	return containerOf(bytes)?.type;
}

export function pictureOrientationOf(bytes: PictureBytes): number {
	const container = containerOf(bytes);
	const exif = container && partsOf(container, bytes).find((part) => part.carries === "exif");
	return exif ? orientationNamedIn(exif.bytes.subarray(exif.tiffAt)) : uprightOrientation;
}

export function withoutPictureMetadata(bytes: PictureBytes): StrippedPicture {
	return rewritten(bytes, (part) => (part.carries === "drawing" ? part.bytes : undefined));
}

export function withoutPrivateMetadata(bytes: PictureBytes): StrippedPicture {
	const orientation = pictureOrientationOf(bytes);
	return rewritten(bytes, (part, container) => {
		if (part.carries === "drawing" || part.carries === "colour profile") return part.bytes;
		if (part.carries === "metadata" || orientation === uprightOrientation) return undefined;
		return container.exifPartOf?.(tiffNaming(orientation));
	});
}

function containerOf(bytes: Uint8Array): PictureContainer | undefined {
	return containers.find((container) => container.opens(bytes));
}

function rewritten(
	bytes: PictureBytes,
	keptOf: (part: ReadPart, container: PictureContainer) => PictureBytes | undefined,
): StrippedPicture {
	const container = containerOf(bytes);
	if (!container) return { bytes, removed: [] };
	const parts = partsOf(container, bytes).map((part) => ({ name: part.name, bytes: part.bytes, kept: keptOf(part, container) }));
	const removed = parts.filter((part) => part.kept !== part.bytes).map((part) => part.name);
	if (removed.length === 0) return { bytes, removed };
	const keptParts = parts.flatMap(({ name, kept }) => (kept ? [{ name, kept }] : []));
	const picture = joined(keptParts.map((part) => part.kept));
	return { bytes: container.sealed?.(picture, keptParts.map((part) => part.name)) ?? picture, removed };
}

function partsOf(container: PictureContainer, bytes: PictureBytes): ReadPart[] {
	const parts: ReadPart[] = [];
	let offset = 0;
	while (offset < bytes.length) {
		const part = partAt(container, bytes, offset, parts);
		parts.push({ ...part, bytes: bytes.subarray(offset, offset + part.length) });
		offset += part.length;
	}
	return parts;
}

function partAt(container: PictureContainer, bytes: PictureBytes, offset: number, partsBefore: ReadPart[]): PicturePart {
	const length = bytes.length - offset;
	if (partsBefore.at(-1)?.endsThePicture) return { name: "after the end", length, carries: "metadata" };
	const part = container.partAt(bytes, offset, partsBefore) ?? { name: "unread", length, carries: "drawing" };
	const isWhole = part.length > 0 && part.length <= length;
	return isWhole ? part : { ...part, length };
}
