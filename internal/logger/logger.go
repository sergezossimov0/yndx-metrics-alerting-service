// Package logger builds the zap logger shared by the server and the agent.
package logger

import (
	"go.uber.org/zap"
)

// New returns a production (JSON) zap logger with the given level, such as
// "debug", "info" or "error", without stack traces. There is no global
// logger: main creates one and passes it to components explicitly, and each
// component derives a child logger with With (for example, with a component
// field).
func New(level string) (*zap.Logger, error) {
	// преобразуем текстовый уровень логирования в zap.AtomicLevel
	lvl, err := zap.ParseAtomicLevel(level)
	if err != nil {
		return nil, err
	}
	// создаём новую конфигурацию логера
	cfg := zap.NewProductionConfig()
	// устанавливаем уровень
	cfg.Level = lvl
	// отключаем стектрейс: он одинаков для однотипных ошибок (например, сетевых)
	// и не несёт диагностической пользы сверх поля caller
	cfg.DisableStacktrace = true
	// создаём логер на основе конфигурации
	return cfg.Build()
}
