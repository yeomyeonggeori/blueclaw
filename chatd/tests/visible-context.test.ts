import { describe, expect, test } from "bun:test";
import { visibleContextSchema } from "@blueclaw/protocol";
import {
	buildVisibleContext,
	decodeHistoryCursor,
	encodeHistoryCursor,
	type ContextCapableAdapter,
} from "../src/visible-context.ts";

function contextMessage(id: string, text: string, sentAtSecond: number, threadRootId = id) {
	return {
		id,
		text,
		author: { userId: `user-${id}`, userName: `handle-${id}`, fullName: `Name ${id}` },
		metadata: { dateSent: new Date(sentAtSecond * 1000) },
		raw: { threadRootId },
	};
}

function fakeAdapter(messages: ReturnType<typeof contextMessage>[], isDM = false): ContextCapableAdapter {
	return {
		name: "fake",
		async fetchMessages() {
			return { messages };
		},
		async fetchThread(threadId: string) {
			return { id: threadId, channelId: "channel-1", channelName: "general", isDM, metadata: {} };
		},
		async getUser(userId: string) {
			return { userId, userName: "sender-handle", fullName: "Sender Name", email: "sender@test", isBot: false };
		},
		threadRootIdOf(raw: unknown) {
			if (typeof raw !== "object" || raw === null || !("threadRootId" in raw)) return undefined;
			return typeof raw.threadRootId === "string" ? raw.threadRootId : undefined;
		},
	};
}

describe("history cursor codec", () => {
	test("round-trips thread and cursor", () => {
		const encoded = encodeHistoryCursor({ threadId: "fake:channel-1", cursor: "page-2" });
		expect(decodeHistoryCursor(encoded)).toEqual({ threadId: "fake:channel-1", cursor: "page-2" });
	});

	test("treats opaque values as bare thread ids", () => {
		expect(decodeHistoryCursor("fake:channel-1")).toEqual({ threadId: "fake:channel-1" });
	});
});

describe("buildVisibleContext", () => {
	test("says which earlier messages were spoken and transcribed", async () => {
		const adapter = { ...fakeAdapter([contextMessage("a", "박예신님께 보내줘", 100), contextMessage("b", "박예시 님이야", 200)]), isTranscribed: (raw: unknown) => raw === "spoken" };
		const spoken = { ...contextMessage("a", "박예신님께 보내줘", 100), raw: "spoken" };
		const context = await buildVisibleContext({ ...adapter, fetchMessages: async () => ({ messages: [spoken, contextMessage("b", "박예시 님이야", 200)] }) }, "fake:channel-1", {});
		expect(context.messages.map((message) => message.isTranscribed)).toEqual([true, undefined]);
	});

	test("says which messages the agent's own account wrote", async () => {
		const asked = contextMessage("a", "hello", 100);
		const answered = { ...contextMessage("b", "안녕하십니까.", 200), author: { userId: "agent", userName: "internkim", fullName: "김인턴", isBot: true, isMe: true } };
		const context = await buildVisibleContext(fakeAdapter([asked, answered, contextMessage("c", "trigger", 300)]), "fake:channel-1", { beforeMessageId: "c" });
		expect(context.messages.map((message) => message.isFromTheAgent)).toEqual([false, true]);
	});

	test("returns messages before the triggering message with sender and channel info", async () => {
		const adapter = fakeAdapter([
			contextMessage("a", "first", 100),
			contextMessage("b", "second", 200),
			contextMessage("c", "trigger", 300),
		]);
		const context = await buildVisibleContext(adapter, "fake:channel-1", {
			beforeMessageId: "c",
			senderId: "user-c",
		});
		expect(context.messages.map((message) => message.text)).toEqual(["first", "second"]);
		expect(context.messages[0]).toMatchObject({
			id: "a",
			speaker: "Name a",
			speakerHandle: "handle-a",
			senderId: "user-a",
			text: "first",
			sentAt: new Date(100 * 1000).toISOString(),
			isBot: false,
		});
		expect(context.sender).toEqual({
			platform: "fake",
			senderID: "user-c",
			handle: "sender-handle",
			email: "sender@test",
			name: "Sender Name",
		});
		expect(context.channelID).toBe("channel-1");
		expect(context.channelName).toBe("general");
		expect(context.conversationType).toBe("channel");
		expect(context.hasMoreBefore).toBe(false);
	});

	test("trims to the limit and reports more history", async () => {
		const messages = Array.from({ length: 5 }, (_, index) =>
			contextMessage(`m${index}`, `message ${index}`, 100 + index),
		);
		const adapter = fakeAdapter([...messages, contextMessage("t", "trigger", 900)]);
		const context = await buildVisibleContext(adapter, "fake:channel-1", { beforeMessageId: "t", limit: 3 });
		expect(context.messages.map((message) => message.text)).toEqual(["message 2", "message 3", "message 4"]);
		expect(context.hasMoreBefore).toBe(true);
	});

	test("drops the triggering message when it is not in the window", async () => {
		const adapter = fakeAdapter([contextMessage("a", "first", 100)]);
		const context = await buildVisibleContext(adapter, "fake:channel-1", { beforeMessageId: "missing" });
		expect(context.messages.map((message) => message.text)).toEqual(["first"]);
	});

	test("reads a direct conversation's top level the way the messenger shows it, oldest first", async () => {
		const adapter = fakeAdapter(
			[
				contextMessage("clock-out", "퇴근시간 지금으로 바꿔줘", 100),
				contextMessage("briefing", "오늘 일정: 김천 출장 (11/23~11/27)", 200),
				contextMessage("approval", "04:30으로 정정할까요?", 300, "clock-out"),
				contextMessage("answer", "해", 400, "clock-out"),
				contextMessage("trigger", "26일까지야", 500),
			],
			true,
		);
		const context = await buildVisibleContext(adapter, "fake:dm-1", {
			beforeMessageId: "trigger",
			onlyExchangeOpenings: true,
		});

		expect(context.messages.map((message) => message.id)).toEqual(["clock-out", "briefing"]);
		expect(context.messagesOpenOtherExchanges).toBe(false);
		expect(context.conversationType).toBe("direct");
	});

	test("keeps channel history limited to exchange openings", async () => {
		const adapter = fakeAdapter([
			contextMessage("root-a", "old root", 100),
			contextMessage("reply-a", "old reply", 200, "root-a"),
			contextMessage("root-b", "recent root", 300),
			contextMessage("reply-b", "recent reply", 400, "root-b"),
			contextMessage("trigger", "new question", 500, "root-b"),
		]);
		const context = await buildVisibleContext(adapter, "fake:channel-1", {
			beforeMessageId: "trigger",
			onlyExchangeOpenings: true,
		});

		expect(context.messages.map((message) => message.id)).toEqual(["root-a", "root-b"]);
		expect(context.messagesOpenOtherExchanges).toBe(true);
	});

	test("keeps a scoped direct thread within the fetched thread history", async () => {
		const adapter = fakeAdapter(
			[
				contextMessage("root-b", "recent root", 300),
				contextMessage("reply-b", "recent reply", 400, "root-b"),
				contextMessage("trigger", "new question", 500, "root-b"),
			],
			true,
		);
		const context = await buildVisibleContext(adapter, "fake:dm-thread-b", {
			beforeMessageId: "trigger",
			onlyExchangeOpenings: false,
		});

		expect(context.messages.map((message) => message.id)).toEqual(["root-b", "reply-b"]);
		expect(context.messagesOpenOtherExchanges).toBe(false);
	});
});

describe("buildVisibleContext room members", () => {
	test("keeps the conversation when reading who is in the room fails", async () => {
		const adapter: ContextCapableAdapter = {
			...fakeAdapter([contextMessage("m1", "earlier", 1)]),
			async roomMemberEmailsOf() {
				throw new Error("relay refused the roster");
			},
		};
		const context = await buildVisibleContext(adapter, "fake:channel-1", { withRoomMembers: true });
		expect(context.messages.map((message) => message.text)).toEqual(["earlier"]);
		expect(context.channelName).toBe("general");
		expect(context.roomMemberEmails).toBeUndefined();
	});
});

describe("buildVisibleContext against the protocol", () => {
	test("sends only fields the protocol declares", async () => {
		const adapter: ContextCapableAdapter = {
			...fakeAdapter([contextMessage("m1", "earlier", 1)]),
			async roomMemberEmailsOf() {
				return ["member1@example.com"];
			},
		};
		const context = await buildVisibleContext(adapter, "fake:channel-1", {
			senderId: "user-m1",
			withRoomMembers: true,
			onlyExchangeOpenings: true,
		});
		const declaredFieldNames = Object.keys(visibleContextSchema.shape);
		const undeclaredFieldNames = Object.keys(context).filter((fieldName) => !declaredFieldNames.includes(fieldName));
		expect(undeclaredFieldNames).toEqual([]);
	});
});
