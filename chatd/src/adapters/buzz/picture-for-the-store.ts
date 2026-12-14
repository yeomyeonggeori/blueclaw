import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { MediaNotConverted, runFfmpeg } from "../../media-conversion.ts";
import { pictureOrientationOf, pictureTypeOf, withoutPictureMetadata, type PictureType } from "./picture-metadata.ts";

const turnFilters: ReadonlyMap<number, string> = new Map([
	[2, "hflip"],
	[3, "hflip,vflip"],
	[4, "vflip"],
	[5, "transpose=cclock_flip"],
	[6, "transpose=clock"],
	[7, "transpose=clock_flip"],
	[8, "transpose=cclock"],
]);

const turnedPictureExtensions: ReadonlyMap<PictureType, string> = new Map([
	["image/jpeg", "jpg"],
	["image/png", "png"],
]);

export async function uprightWithoutMetadata(original: Uint8Array<ArrayBuffer>): Promise<Uint8Array<ArrayBuffer>> {
	const orientation = pictureOrientationOf(original);
	const upright = await turnedUpright(original, orientation);
	if (!upright) return original;
	const { bytes, removed } = withoutPictureMetadata(upright);
	if (bytes === original) return original;
	console.log("a picture is kept without its metadata", {
		removed,
		turnedFromOrientation: orientation,
		originalBytes: original.byteLength,
		keptBytes: bytes.byteLength,
	});
	return bytes;
}

async function turnedUpright(
	original: Uint8Array<ArrayBuffer>,
	orientation: number,
): Promise<Uint8Array<ArrayBuffer> | undefined> {
	const filter = turnFilters.get(orientation);
	if (!filter) return original;
	const pictureType = pictureTypeOf(original);
	const extension = pictureType && turnedPictureExtensions.get(pictureType);
	if (!extension) {
		console.warn("a picture that names its orientation is handed over as it is", { pictureType, orientation });
		return undefined;
	}
	return turned(original, pictureType, extension, filter).catch((error: unknown) => {
		if (!(error instanceof MediaNotConverted)) throw error;
		console.warn("a picture that names its orientation is handed over as it is", { pictureType, orientation, reason: error.message });
		return undefined;
	});
}

async function turned(
	original: Uint8Array<ArrayBuffer>,
	pictureType: PictureType,
	extension: string,
	filter: string,
): Promise<Uint8Array<ArrayBuffer>> {
	const directory = await mkdtemp(join(tmpdir(), "chatd-upright-"));
	try {
		const source = join(directory, `source.${extension}`);
		const output = join(directory, `upright.${extension}`);
		await Bun.write(source, original);
		await runFfmpeg(["-noautorotate", "-i", source, "-vf", filter, "-frames:v", "1", "-update", "1", "-q:v", "2", output], pictureType);
		return await Bun.file(output).bytes();
	} finally {
		await rm(directory, { recursive: true, force: true });
	}
}
