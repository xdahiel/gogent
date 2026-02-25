package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"gogent/internal/agent"
	"gogent/internal/config"
	"gogent/internal/httpapi"
	"gogent/internal/llm/openai"
	"gogent/internal/session"
	"gogent/internal/skills"
	"gogent/internal/tools"
)

func main() {
	configPath := os.Getenv("CONFIG_FILE")
	cfg, err := config.Load(configPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}

	if cfg.OpenAI.APIKey == "" {
		log.Println("warning: openai.api_key is empty (or OPENAI_API_KEY not set)")
	}

	model := openai.NewChatModel(openai.Config{
		BaseURL: cfg.OpenAI.BaseURL,
		APIKey:  cfg.OpenAI.APIKey,
		Model:   cfg.DefaultModel,
		Timeout: cfg.OpenAITimeout(),
	})

	sessionStore, err := session.NewStore(cfg.SessionDBPath)
	if err != nil {
		log.Fatalf("init session store failed: %v", err)
	}
	defer sessionStore.Close()
	toolReg := tools.NewRegistry(tools.DefaultTools())
	skillReg := skills.NewRegistry()

	agentSvc := agent.NewService(cfg, model, sessionStore, toolReg, skillReg)
	api := httpapi.NewServer(cfg, agentSvc, sessionStore, toolReg, skillReg)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler("./web"),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}

	log.Printf("agent service listening on %s", cfg.Addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
