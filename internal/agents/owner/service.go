package owner

import (
	"context"
	"log"

	"fennec/internal/integrationcatalog"
)

// Deps is what the thread service hands the owner agent (FEN-443): the
// board's data and actions, and live control of the ingestions. Events
// reach it through the board: the person's channel messages, thread
// events (NoteMainEvents) and ingestion findings (board.Store.WakeOwner)
// are channel messages it is woken for.
type Deps struct {
	Board Board
	// Ingestions is the thread service's ingestion supervisor (FEN-334);
	// nil leaves the ingestion tool to the stored feed.
	Ingestions IngestionControl
	// DiscordReply sends replies back to Discord channels, threads, or DMs
	// monitored by a Routine (FEN-554).
	DiscordReply DiscordReplyFunc
	// DiscordWebSend sends Discord messages as the logged-in web user (FEN-554).
	DiscordWebSend DiscordWebSendFunc
	// NotionReply posts comments to Notion pages or discussions (FEN-714).
	NotionReply NotionReplyFunc
	// IntegrationCall reads connected Integrations directly (FEN-780).
	IntegrationCall IntegrationCallFunc
	// LocalIntegrations lists project-local external CLI Integrations (FEN-903).
	LocalIntegrations func(project string) []integrationcatalog.LocalIntegration
	// Outbound drafts messages to outside people and sends them once the
	// person approved (FEN-715).
	Outbound *Outbound
}

// Start runs the projects' owner agents beside the thread service until ctx
// ends, and returns at once. Its settings come from the environment
// (FENNEC_OWNER_*, see ReuseConfigFromEnv; the watcher review's, see
// WatchReviewConfigFromEnv).
func Start(ctx context.Context, d Deps) <-chan struct{} {
	done := make(chan struct{})
	r := Runner{Store: d.Board, Ingestions: d.Ingestions, DiscordReply: d.DiscordReply, DiscordWebSend: d.DiscordWebSend, NotionReply: d.NotionReply, IntegrationCall: d.IntegrationCall, LocalIntegrations: d.LocalIntegrations, Outbound: d.Outbound, Reuse: ReuseConfigFromEnv(), Watch: WatchReviewConfigFromEnv(), Demand: DemandConfigFromEnv(), Agenda: AgendaConfigFromEnv(), Usage: boardQuota(d.Board), ModelUsage: boardQuotaNow(d.Board)}
	go func() {
		defer close(done)
		if err := r.Run(ctx); err != nil {
			log.Printf("main channel: %v", err)
		}
	}()
	return done
}
