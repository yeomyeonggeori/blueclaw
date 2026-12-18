import { describe, expect, test } from "bun:test";
import { CardRefused, cardContract, compileCard } from "../src/card.ts";

const expenseCard = [
	'root = Card(Column([title, memo, actions]))',
	'title = Text("Taxi 48,000 KRW from 박예시")',
	'memo = TextField("Note", $/memo)',
	'actions = Row([approve, reject])',
	'approve = Button(Text("Approve"), variant="primary", action=Event("approve", {memo: $/memo}))',
	'reject = Button(Text("Reject"), action=Event("reject", {memo: $/memo}))',
].join("\n");

describe("a card", () => {
	test("compiles to one A2UI surface and offers each button as an answer", () => {
		const compiled = compileCard(expenseCard);
		expect(compiled.messages).toHaveLength(1);
		expect(compiled.messages[0]).toMatchObject({ version: "1.0", createSurface: { surfaceId: "main" } });
		expect(compiled.actions).toEqual([
			{ key: "approve", label: "Approve" },
			{ key: "reject", label: "Reject" },
		]);
	});

	test("may come wrapped in its own block tags", () => {
		expect(compileCard(`<a2ui>\n${expenseCard}\n</a2ui>`).actions).toHaveLength(2);
	});

	test("names the line a model has to fix", () => {
		expect(() => compileCard(expenseCard.replace("Text(\"Taxi", "Txt(\"Taxi"))).toThrow(/Txt/);
	});

	test("refuses a component the messenger does not draw", () => {
		expect(() => compileCard('root = Image("https://example.com/a.png")\nok = Button(Text("OK"), action=Event("ok"))')).toThrow(CardRefused);
	});

	test("refuses two buttons that send the same event, since the answer could not tell them apart", () => {
		const card = [
			'root = Card(Row([korean, western]))',
			'korean = Button(Text("한식"), action=Event("pick_lunch", {menu: "한식"}))',
			'western = Button(Text("양식"), action=Event("pick_lunch", {menu: "양식"}))',
		].join("\n");
		expect(() => compileCard(card)).toThrow(/pick_lunch/);
	});

	test("refuses a card nobody can answer", () => {
		expect(() => compileCard('root = Text("Nothing to press")')).toThrow(/at least one Button/);
	});

	test("labels a button whose text is not written out by its event name", () => {
		const card = 'root = Column([pick])\npick = Button(Text($/label), action=Event("pick"))\n$/label = "Pick"';
		expect(compileCard(card).actions).toEqual([{ key: "pick", label: "pick" }]);
	});

	test("tells the model only the components a card may use", () => {
		const contract = cardContract();
		expect(contract).toContain("ChoicePicker(");
		expect(contract).not.toContain("• Image(");
		expect(contract).toContain('Event("approve_expense"');
	});
});
