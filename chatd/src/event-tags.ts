const REPLY_KIND_TAG = "reply-kind";
const FAILURE_TEXT_TAG = "failure-text";
const RAW_REASON = "raw";
const WORDS_ONLY_ANSWER = "words-only";
const ANSWERS_TAG = "answers";
const TYPING_STOPPED_TAG = ["typing", "stopped"];
const WEBHOOK_TAG = "webhook";

export type ReplyKind = "progress" | "checkpoint" | "error";

export function tagsOf(raw: unknown): string[][] {
	if (typeof raw !== "object" || raw === null || !("tags" in raw) || !Array.isArray(raw.tags)) return [];
	return raw.tags.filter(isTag);
}

function isTag(candidate: unknown): candidate is string[] {
	return Array.isArray(candidate) && candidate.every((entry) => typeof entry === "string");
}

export function replyKindTag(kind: ReplyKind): string[] {
	return [REPLY_KIND_TAG, kind];
}

export function carriesReplyKind(tags: string[][], kind: ReplyKind): boolean {
	return tags.some((tag) => tag[0] === REPLY_KIND_TAG && tag[1] === kind);
}

export function answersTags(messageIDs: string[]): string[][] {
	return messageIDs.length > 0 ? [[ANSWERS_TAG, ...messageIDs]] : [];
}

export function answeredMessageIDsIn(tags: string[][]): string[] {
	return tags.filter((tag) => tag[0] === ANSWERS_TAG).flatMap((tag) => tag.slice(1));
}

export function webhookTag(name: string): string[] {
	return [WEBHOOK_TAG, name];
}

export function webhookNamedIn(tags: string[][]): string | undefined {
	return tags.find((tag) => tag[0] === WEBHOOK_TAG)?.[1];
}

export type HostKeys = { agentPubkeyHex?: string; webhookPubkeyHex?: string };

export function webhookThatWrote(event: { pubkey: string; tags: string[][] }, { webhookPubkeyHex }: HostKeys): string | undefined {
	return event.pubkey === webhookPubkeyHex ? webhookNamedIn(event.tags) : undefined;
}

export function typingStoppedTag(): string[] {
	return [...TYPING_STOPPED_TAG];
}

export function saysTypingStopped(tags: string[][]): boolean {
	return tags.some((tag) => tag[0] === TYPING_STOPPED_TAG[0] && tag[1] === TYPING_STOPPED_TAG[1]);
}

export type FailureText = { isRawFailure?: true; isWordsOnlyAnswer?: true; failureCause?: string };

export function rawFailureTag(cause: string | undefined): string[] {
	return failureTextTag(RAW_REASON, cause);
}

export function wordsOnlyAnswerTag(cause: string | undefined): string[] {
	return failureTextTag(WORDS_ONLY_ANSWER, cause);
}

function failureTextTag(kind: string, cause: string | undefined): string[] {
	return cause ? [FAILURE_TEXT_TAG, kind, cause] : [FAILURE_TEXT_TAG, kind];
}

export function failureTextOf(tags: string[][]): FailureText {
	const [, kind, cause] = tags.find((tag) => tag[0] === FAILURE_TEXT_TAG) ?? [];
	if (kind !== RAW_REASON && kind !== WORDS_ONLY_ANSWER) return {};
	return {
		...(kind === RAW_REASON ? { isRawFailure: true } : { isWordsOnlyAnswer: true }),
		...(cause && { failureCause: cause }),
	};
}
