package routes

import (
	strings "strings"

	fiber "github.com/gofiber/fiber/v3"

	mcp "todoboard/server/mcp"
)

// The tools /mcp offers (see server/mcp for the protocol and the rules a tool
// follows). A tool is declared with its route, by mcp="tool_name" in the
// handler's @route(...), and the route table (routes_generated.go) registers it with
// mcp.ForRoute: the same handler, the same checks on its arguments, so the
// two doors answer the same way and refuse for the same reasons. A tool that
// adds to its route's answer (where to send a file's bytes) names a call=
// that does; those live in mcp_tools_accounts.go.
//
// The rule: every route an API key may call has a tool, or an mcp_http
// reason in its declaration for staying HTTP only. mcp_parity_test.go fails
// until that holds. What a key may not call -- managing API keys, setting
// your own password, PIN or two-factor, and the owner's screens -- needs a browser session (access=SessionOnly), so it has
// no tool either.
//
// After adding or changing a tool, run scripts/api_docs.sh to rewrite the
// route table, config/mcp.json, config/api.md and config/mcp.md; the tests fail until they
// are current.
//
// An app's tools that stand for no route go in a new file in this package
// (mcp_tools_<feature>.go), registered from registerMCPTools below.

func ( handlers *Handlers ) registerMCPTools( server *mcp.Server ) {
	handlers.registerDeclaredTools( server )
}

// boardInstructions is this app's own addition to what initialize tells the
// model: boards carry notes and a purpose that an agent should read first.
const boardInstructions = "A board can carry notes (links, documents, an index) and, if its Purpose section is on, a purpose (what it is for and how to work on it). Before working on a board, read them with get_board_notes, or from board.notes and board.purpose in get_board, and work the way any purpose says. When you find or make something the board should remember, add it to the notes with update_board_notes."

// mcpInstructions is what initialize tells the model before any tool (spec
// MCP-18): the tools are the HTTP API, and when one call at a time is not
// enough, mint_api_key gives the agent a short-lived key to call that API
// itself, from a script or a VM. The addresses are the ones this client
// reached, so they work wherever the app is served.
func ( handlers *Handlers ) mcpInstructions( c fiber.Ctx ) ( text string ) {
	base := strings.TrimRight( c.BaseURL() , "/" )
	text = "These tools are this app's HTTP API, one route each, run with your key's role. " +
		"For bulk work (many calls), large data, or a route with no tool, call mint_api_key: it returns a short-lived " +
		"API key (one hour unless you ask for up to 24) and this server's base_url. Use it from a shell, script or VM " +
		"with the header Authorization: Bearer <credential> against " + base + "/api/..."
	text += ". The API reference, as Markdown, is at " + base + "/api/api.md (send the same header)"
	text += ". When the job is done, POST {} to " + base + "/api/keys/self/revoke with that key to revoke it."
	text += " " + boardInstructions
	return
}
