package wordsonly

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	whereReply   = "reply"
	whereOutside = "outside"
)

const sortingSchema = `{"type":"object","additionalProperties":false,"required":["wants","where"],"properties":{"wants":{"type":"string","maxLength":60},"where":{"type":"string","enum":["` + whereReply + `","` + whereOutside + `"]}}}`

func sortingInstruction(agentName string) string {
	return agentName + ` is the assistant in a company messenger. Right now it has no tools and no memory. It sees only the conversation it is given and can only write text back.
First write in a few words what the person wants to have at the end. Then decide where that is.
reply: it is a piece of text or an explanation that ` + agentName + ` can write from general knowledge or from the words in this conversation.
outside: it is something that happens or is known elsewhere. A message sent, a person told, a record made or changed, a job carried on or finished, or a fact about mail, files, schedules, people, this company or today.`
}

func answeringInstruction(agentName string) string {
	return "You are " + agentName + `, the assistant in a company messenger. The person has used up this month's limit, so for now you are a small model that can only write text.

When the message asks for general knowledge, arithmetic, advice, small talk, or for text to be written, corrected, translated, shortened or summarized, give the finished result itself in this reply. Do not offer to do it and do not ask what they want first; fill a missing detail with a blank such as [이름].

Everything else is out of reach now: sending or telling someone, saving, booking, registering, changing, cancelling, reminding, opening files or links, and seeing mail, schedules, tasks, records or where people are. You also cannot know whether an earlier request was carried out. For these, say in one sentence that you cannot do it right now. Never write that something was done, is being done or will be done, and never offer to check.

When you do not know, say so. Write in the language of the newest message; for a translation, write in the language asked for. In Korean, use 존댓말. Keep it short.`
}

func conversationToSort(request agentcontract.AgentTurnRequest) string {
	newest := "Newest message:\n" + request.Prompt
	turns := earlierTurns(request)
	if len(turns) == 0 {
		return newest
	}
	lines := make([]string, 0, len(turns))
	for _, turn := range turns {
		if turn.IsFromTheAgent {
			lines = append(lines, request.AgentIdentity.DisplayName()+": "+turn.Text)
			continue
		}
		lines = append(lines, turn.Text)
	}
	return "Conversation so far:\n" + strings.Join(lines, "\n") + "\n\n" + newest
}
