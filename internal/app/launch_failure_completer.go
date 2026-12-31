package app

import (
	"log/slog"

	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueclaw/internal/launchfailure"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/wordsonly"
)

func newLaunchFailureCompleter(runtimeConfiguration config.RuntimeConfiguration, logger *slog.Logger, directory identityDirectory, kernel agentKernel, services taskServices) *launchfailure.Completer {
	completer := launchfailure.NewCompleter(services.taskRunService, kernel.taskTierLanguageModels.High)
	completer.UseCompanyLocaleProvider(directory.companyLocaleProvider)
	wordsOnlyModel, errorValue := llm.NewConfiguredWordsOnlyModel(runtimeConfiguration)
	if errorValue != nil {
		logger.Error("words-only model configuration failed", "error", errorValue.Error())
		return completer
	}
	if wordsOnlyModel != nil {
		completer.UseWordsOnlyAnswerer(wordsonly.NewAnswerer(wordsOnlyModel))
	}
	return completer
}
