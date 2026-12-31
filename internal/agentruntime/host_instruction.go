package agentruntime

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func hostInstructionForRequest(request agentcontract.AgentTurnRequest, isRehearsal bool) string {
	instruction := "Approvals and user input: Call capability and file tools directly. The runtime pauses for the requester's approval before any call that needs it, so never ask permission yourself. That pause ends your turn until they answer, so leave such a call for last: first do the rest of what was asked and tell them what you can already answer. Reading or listing workspace data such as calendar events, tasks, or files never needs approval. Ask the user only when their choice or free-form input is required; ask in your reply, and their answer comes back as a new message."
	instruction += "\n\nRecipients: Send capabilities resolve recipients themselves. Pass the name the user gave, without honorific or particle, or a personID a tool result showed, as personHint, without searching memory or the web for contact details, and never ask the user for account IDs or handles. Do not search for, disambiguate, or invent the recipient yourself before invoking it. When a result returns candidates, ask the user which one, naming each candidate by name and address, then pass the chosen candidate's personID; never offer someone the result did not return. On recipient_not_found tell the user that name is not registered and ask only for the correct name."
	instruction += "\n\nPrivacy boundary applies to direct messages and channels, NOT to work tasks. A message read answers with what both the requester and you can open, and the messenger decides that on every call: it refuses a conversation either of you is not in and says which of you was refused. You are not in a direct conversation between two other people, the requester's with a colleague included, so that one is read by the requester themself and not through you. Being an admin changes none of this. Work tasks are shared, not private: you may look up anyone's tasks. task_list defaults to the requester's tasks. Set targetPersonHint for one specific person, or scope to all only when the user explicitly asks for workspace-wide tasks. Never tell the user you can only see their own tasks."
	if !isRehearsal && offersLearnedSkills(request.AvailableSkills) {
		instruction += "\n\nLearned skills: skills named " + learnedSkillNamePrefix + "… were learned from this requester's corrections of earlier work. When one shapes what you do, say so in a short clause of your reply, so they can correct it if it is wrong."
	}
	return instruction
}

func offersLearnedSkills(skills []agentcontract.SkillInstruction) bool {
	for _, skill := range skills {
		if strings.HasPrefix(skill.Name, learnedSkillNamePrefix) {
			return true
		}
	}
	return false
}
