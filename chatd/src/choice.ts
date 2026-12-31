import type { CardPress } from "./card-press.ts";

export type PersonalAskOption = {
	key: string;
	label: string;
	isRecommended: boolean;
	press?: CardPress;
};

export type PersonalAskResolution = {
	key?: string;
};

export type PersonalAsk = {
	interactionID: string;
	kind: "choice" | "approval";
	targetExternalID: string;
	options: PersonalAskOption[];
	card?: unknown[];
	resolution?: PersonalAskResolution;
};

export type AnsweredChoice = {
	interactionID: string;
	key: string;
	values?: Record<string, unknown>;
};
