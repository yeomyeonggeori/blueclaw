import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { MediaNotConverted, runFfmpeg } from "../media-conversion.ts";
import { pictureOrientationOf, pictureTypeOf, withoutPictureMetadata } from "./metadata.ts";
import type { PictureBytes, PictureType } from "./part.ts";

const turnFilters: ReadonlyMap<number, string> = new Map([
	[2, "hflip"],
	[3, "hflip,vflip"],
	[4, "vflip"],
	[5, "transpose=cclock_flip"],
	[6, "transpose=clock"],
	[7, "transpose=clock_flip"],
	[8, "transpose=cclock"],
]);

type Encoding = { extension: string; quality: string[] };

const turnedEncodings: ReadonlyMap<PictureType, Encoding> = new Map([
	["image/jpeg", { extension: "jpg", quality: ["-q:v", "2"] }],
	["image/png", { extension: "png", quality: [] }],
	["image/webp", { extension: "webp", quality: ["-quality", "90"] }],
]);

export async function uprightWithoutMetadata(original: PictureBytes): Promise<PictureBytes> {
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

async function turnedUpright(original: PictureBytes, orientation: number): Promise<PictureBytes | undefined> {
	const filter = turnFilters.get(orientation);
	const pictureType = pictureTypeOf(original);
	const encoding = pictureType && turnedEncodings.get(pictureType);
	if (!filter || !encoding) return original;
	return turned(original, pictureType, encoding, filter).catch((error: unknown) => {
		if (!(error instanceof MediaNotConverted)) throw error;
		console.warn("a picture that names its orientation is handed over as it is", { pictureType, orientation, reason: error.message });
		return undefined;
	});
}

async function turned(
	original: PictureBytes,
	pictureType: PictureType,
	{ extension, quality }: Encoding,
	filter: string,
): Promise<PictureBytes> {
	const directory = await mkdtemp(join(tmpdir(), "chatd-upright-"));
	try {
		const source = join(directory, `source.${extension}`);
		const output = join(directory, `upright.${extension}`);
		await Bun.write(source, original);
		await runFfmpeg(["-noautorotate", "-i", source, "-vf", filter, "-frames:v", "1", "-update", "1", ...quality, output], pictureType);
		return await Bun.file(output).bytes();
	} finally {
		await rm(directory, { recursive: true, force: true });
	}
}
