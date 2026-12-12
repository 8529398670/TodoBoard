package routes

import (
	json "encoding/json"
	errors "errors"
	strconv "strconv"
	strings "strings"
	utf8 "unicode/utf8"

	fiber "github.com/gofiber/fiber/v3"
	jsonschema "github.com/invopop/jsonschema"

	access "todoboard/server/access"
	db "todoboard/server/db"
	models "todoboard/server/models"
	security "todoboard/server/security"
)

// Board and card routes are written once and mounted twice: under
// /api/boards for signed-in people and under /api/shared for guests holding
// a share link. The only difference between the two is the middleware in
// this file, which turns the request into an access.Principal. After that a
// handler cannot tell -- and does not need to know -- which kind of caller it
// has; server/access decides what each may do.

type principalKey string

const keyPrincipal principalKey = "board_principal"

// ShareTokenHeader carries a share link credential. A custom header rather
// than a cookie means a page on another site cannot make a browser send it,
// so guest writes need no CSRF token.
const ShareTokenHeader = "X-Share-Token"
const GuestNameHeader = "X-Guest-Name"

// principalFrom is who a board route acts for: the share link SharePrincipal
// found (an /api/shared route), else the signed-in account. An MCP tool runs
// its route's handler on the /mcp request, where no route middleware ran, so
// the account comes from the actor there too.
func principalFrom( c fiber.Ctx ) ( principal *access.Principal ) {
	principal , _ = c.Locals( keyPrincipal ).( *access.Principal )
	if principal != nil { return }
	if actor := security.ActorFrom( c ); actor != nil && actor.User != nil {
		principal = &access.Principal{ UserID: actor.User.ID , Key: actor.APIKey , Name: actor.User.DisplayName , Store: security.StoreFrom( c ) , ReadOnly: actor.Role == models.RoleViewer }
	}
	return
}

// The path parts of the board routes, shared by their request types. A
// board is named by its id or its URL slug.
type boardPath struct {
	BoardID boardRef `json:"board" path:"board_id" jsonschema_description:"The board's id, or its URL slug (the part after /b/), from list_boards."`
}

// boardRef is a board's id or slug. In a URL it is text; an agent may send the
// id as a number, as get_board shows it.
type boardRef string

func ( ref *boardRef ) UnmarshalJSON( raw []byte ) ( err error ) {
	var text string
	if err = json.Unmarshal( raw , &text ); err == nil {
		*ref = boardRef( text )
		return
	}
	var number json.Number
	if err = json.Unmarshal( raw , &number ); err == nil { *ref = boardRef( number.String() ) }
	return
}

func ( boardRef ) JSONSchema() ( schema *jsonschema.Schema ) {
	schema = &jsonschema.Schema{ OneOf: []*jsonschema.Schema{
		{ Type: "string" , MinLength: &minimumRefLength },
		{ Type: "integer" , Minimum: json.Number( "1" ) },
	} }
	return
}

var minimumRefLength uint64 = 1

type listPath struct {
	boardPath
	ListID uint64 `json:"list_id" path:"list_id" jsonschema_description:"A column's id, from get_board (board.lists)."`
}

type cardPath struct {
	boardPath
	CardID uint64 `json:"card_id" path:"card_id" jsonschema_description:"A card's id, from get_board or find_cards."`
}

type labelPath struct {
	boardPath
	LabelID uint64 `json:"label_id" path:"label_id" jsonschema_description:"A label's id, from get_board (board.labels)."`
}

type itemPath struct {
	cardPath
	ItemID uint64 `json:"item_id" path:"item_id" jsonschema_description:"A checklist item's id, from get_card."`
}

type commentPath struct {
	cardPath
	CommentID uint64 `json:"comment_id" path:"comment_id" jsonschema_description:"A comment's id, from list_comments."`
}

// boardAt is boardFor for a declared route: the board its path names,
// refused (as the error) unless the caller can see some of it.
func ( handlers *Handlers ) boardAt( c fiber.Ctx , ref boardRef ) ( principal *access.Principal , board *models.Board , err error ) {
	principal = principalFrom( c )
	board , refused := handlers.loadBoard( principal , string( ref ) )
	if refused != nil { err = refused }
	return
}

// requireBoardAt is boardAt plus a minimum board-wide level.
func ( handlers *Handlers ) requireBoardAt( c fiber.Ctx , ref boardRef , minimum access.Level ) ( principal *access.Principal , board *models.Board , err error ) {
	principal = principalFrom( c )
	board , refused := handlers.loadBoardAt( principal , string( ref ) , minimum )
	if refused != nil { err = refused }
	return
}

// requireCardAt is the card a cardPath names, at a minimum level on it.
func ( handlers *Handlers ) requireCardAt( c fiber.Ctx , path *cardPath , minimum access.Level ) ( principal *access.Principal , board *models.Board , card *models.Card , err error ) {
	principal , board , err = handlers.boardAt( c , path.BoardID )
	if err != nil { return }
	card , refused := handlers.loadCard( principal , board , path.CardID , minimum )
	if refused != nil {
		board = nil
		err = refused
	}
	return
}

// refuseLimitedKey and refuseOnlyBoardsKey are security.Guard's middleware
// of the same names, asked inside a handler so that an MCP tool, which runs
// no route middleware, is held to them too. nil when the caller may go on.
func refuseLimitedKey( c fiber.Ctx ) ( err error ) {
	if security.APIKeyFrom( c ).Limited() { err = refuse( fiber.StatusForbidden , security.KeyBoardsRefusal ) }
	return
}

func refuseOnlyBoardsKey( c fiber.Ctx ) ( err error ) {
	if security.APIKeyFrom( c ).OnlyBoards() { err = refuse( fiber.StatusForbidden , security.KeyBoardsRefusal ) }
	return
}

// modelErr is modelRefusal as a declared route's error.
func modelErr( model_err error ) ( err error ) {
	err = modelRefusal( model_err )
	return
}

// MemberPrincipal runs after RequireLogin. For anything other than a GET it
// also checks the CSRF token, which every write body carries -- once here
// rather than in each of the handlers below.
func ( handlers *Handlers ) MemberPrincipal( c fiber.Ctx ) ( err error ) {
	actor := security.ActorFrom( c )
	if actor == nil {
		err = c.Status( fiber.StatusUnauthorized ).JSON( fiber.Map{ "error": "not authenticated" } )
		return
	}
	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		var body struct {
			CSRFToken string `json:"csrf_token"`
		}
		json.Unmarshal( c.Body() , &body )
		if handlers.Guard.CheckCSRF( c , body.CSRFToken ) == false {
			err = forbidden( c , "invalid csrf token" )
			return
		}
	}
	c.Locals( keyPrincipal , &access.Principal{ UserID: actor.User.ID , Key: actor.APIKey , Name: actor.User.DisplayName , Store: handlers.store( c ) , ReadOnly: actor.Role == models.RoleViewer } )
	err = c.Next()
	return
}

// SharePrincipal resolves the share link in X-Share-Token. A bad, expired,
// or revoked link always answers 404 share_link_invalid.
func ( handlers *Handlers ) SharePrincipal( c fiber.Ctx ) ( err error ) {
	// A guest has no session: the link alone names the instance it belongs
	// to, and the request is bound to that one before anything is read (spec
	// INST-7). A scope that does not resolve answers like a bad link.
	token := c.Get( ShareTokenHeader )
	store , bind_err := handlers.Guard.Bind( c , token )
	var link *models.ShareLink
	if bind_err == nil { link = models.LoadShareLink( store , token ) }
	if link == nil {
		err = notFound( c , "share_link_invalid" )
		return
	}
	// Asked here so that one answer covers every route below, and a paused
	// quick link looks the same as a link that never was.
	board , get_err := models.GetBoard( store , link.BoardID )
	if get_err != nil || access.LinkUsable( link , board ) == false {
		err = notFound( c , "share_link_invalid" )
		return
	}
	name := strings.TrimSpace( c.Get( GuestNameHeader ) )
	if utf8.RuneCountInString( name ) > 40 || utf8.ValidString( name ) == false { name = "" }
	// Stored with a marker; the UI and push text word it ("Sam (guest)").
	c.Locals( keyPrincipal , &access.Principal{ Share: link , Name: "guest:" + name , Store: store } )
	err = c.Next()
	return
}

func paramID( c fiber.Ctx , name string ) ( id uint64 , ok bool ) {
	id , err := strconv.ParseUint( c.Params( name ) , 10 , 64 )
	ok = err == nil && id > 0
	return
}

// refusal (admin.go) is a rule saying no, apart from how it is delivered: an
// HTTP handler sends it as a status and an error body, an MCP tool hands it to
// the model as a tool error. The checks below return one so both doors refuse
// for the same reasons in the same words.

// boardFor loads :board_id and refuses with 404 unless the principal can at
// least see some of it.
func ( handlers *Handlers ) boardFor( c fiber.Ctx ) ( principal *access.Principal , board *models.Board , err error ) {
	principal = principalFrom( c )
	board , refused := handlers.loadBoard( principal , c.Params( "board_id" ) )
	if refused != nil {
		err = refused.send( c )
	}
	return
}

// loadBoard is boardFor without the request: ref is the numeric ID or a
// board's URL slug (never all digits, so the two cannot be confused). Either
// way the access check is the same, so a slug confirms nothing a number
// would not. 404 rather than 403, so a board's existence is not confirmed to
// someone who cannot open it.
func ( handlers *Handlers ) loadBoard( principal *access.Principal , ref string ) ( board *models.Board , refused *refusal ) {
	board_id , parse_err := strconv.ParseUint( ref , 10 , 64 )
	if parse_err != nil || board_id == 0 {
		board_id = models.BoardIDForSlug( principal.Store , ref )
	}
	if board_id == 0 || principal == nil {
		refused = refuse( fiber.StatusNotFound , "board_not_found" )
		return
	}
	loaded , get_err := models.GetBoard( principal.Store , board_id )
	if get_err != nil {
		refused = refuse( fiber.StatusNotFound , "board_not_found" )
		return
	}
	if access.Board( principal , loaded ) == access.None && handlers.canSeeAnyCard( principal , loaded ) == false {
		refused = refuse( fiber.StatusNotFound , "board_not_found" )
		return
	}
	board = loaded
	return
}

func ( handlers *Handlers ) canSeeAnyCard( principal *access.Principal , board *models.Board ) ( result bool ) {
	// Asked here because the lookup below reads the user's card index, not
	// server/access, so it would otherwise let a limited key through.
	if access.KeyAllows( principal , board.ID ) == false { return }
	if principal.Share != nil {
		result = access.LinkUsable( principal.Share , board ) && ( principal.Share.CardID != 0 || principal.Share.ListID != 0 )
		return
	}
	found := false
	principal.Store.ForEachPrefix( db.BucketUserCards , db.Key( principal.UserID , board.ID ) ,
		func() any { return &models.CardRef{} } ,
		func( key []byte , item any ) bool {
			found = true
			return false
		} )
	result = found
	return
}

// requireBoard is boardFor plus a minimum board-wide level.
func ( handlers *Handlers ) requireBoard( c fiber.Ctx , minimum access.Level ) ( principal *access.Principal , board *models.Board , err error ) {
	principal = principalFrom( c )
	board , refused := handlers.loadBoardAt( principal , c.Params( "board_id" ) , minimum )
	if refused != nil {
		err = refused.send( c )
	}
	return
}

func ( handlers *Handlers ) loadBoardAt( principal *access.Principal , ref string , minimum access.Level ) ( board *models.Board , refused *refusal ) {
	board , refused = handlers.loadBoard( principal , ref )
	if refused != nil { return }
	if access.Board( principal , board ) < minimum {
		refused = writeRefusal( board , minimum )
		board = nil
	}
	return
}

// writeRefusal is the 403 for too low a level, or, when the board is archived
// for everyone and the call wanted to change something, a 409 that says so:
// nobody may change an archived board, so asking for more rights would not
// help.
func writeRefusal( board *models.Board , minimum access.Level ) ( refused *refusal ) {
	if board != nil && board.Archived() && minimum >= access.Edit {
		refused = refuse( fiber.StatusConflict , "board_archived" )
		return
	}
	refused = refuse( fiber.StatusForbidden , "forbidden" )
	return
}

// requireCard loads :card_id on an already-loaded board and checks the
// principal's level on that card.
func ( handlers *Handlers ) requireCard( c fiber.Ctx , minimum access.Level ) ( principal *access.Principal , board *models.Board , card *models.Card , err error ) {
	principal , board , err = handlers.boardFor( c )
	if board == nil { return }
	card_id , _ := paramID( c , "card_id" )
	card , refused := handlers.loadCard( principal , board , card_id , minimum )
	if refused != nil {
		board = nil
		err = refused.send( c )
	}
	return
}

// loadCard is requireCard on an already-loaded board, without the request.
func ( handlers *Handlers ) loadCard( principal *access.Principal , board *models.Board , card_id uint64 , minimum access.Level ) ( card *models.Card , refused *refusal ) {
	if card_id == 0 {
		refused = refuse( fiber.StatusNotFound , "card_not_found" )
		return
	}
	loaded , get_err := models.GetCard( principal.Store , board.ID , card_id )
	level := access.Card( principal , board , loaded )
	if get_err != nil || level == access.None {
		refused = refuse( fiber.StatusNotFound , "card_not_found" )
		return
	}
	if level < minimum {
		refused = writeRefusal( board , minimum )
		return
	}
	card = loaded
	return
}

// bindBody decodes a JSON body, answering 400 itself when it cannot.
func bindBody( c fiber.Ctx , body any ) ( ok bool , err error ) {
	if c.Bind().JSON( body ) != nil {
		err = badRequest( c , "malformed request body" )
		return
	}
	ok = true
	return
}

// modelError maps the errors models return onto responses, so every handler
// answers the same way for the same failure.
func modelError( c fiber.Ctx , model_err error ) ( err error ) {
	err = modelRefusal( model_err ).send( c )
	return
}

func modelRefusal( model_err error ) ( refused *refusal ) {
	switch {
	case errors.Is( model_err , models.ErrBadInput ):
		refused = refuse( fiber.StatusBadRequest , "invalid_input" )
	case errors.Is( model_err , models.ErrStale ):
		refused = refuse( fiber.StatusConflict , "card_stale" )
	case errors.Is( model_err , models.ErrBoardTextStale ):
		refused = refuse( fiber.StatusConflict , "board_text_stale" )
	case errors.Is( model_err , models.ErrPurposeOff ):
		refused = refuse( fiber.StatusConflict , "purpose_off" )
	case errors.Is( model_err , models.ErrBoardNotFound ):
		refused = refuse( fiber.StatusNotFound , "board_not_found" )
	case errors.Is( model_err , models.ErrCardNotFound ):
		refused = refuse( fiber.StatusNotFound , "card_not_found" )
	case errors.Is( model_err , models.ErrListNotFound ):
		refused = refuse( fiber.StatusNotFound , "list_not_found" )
	case errors.Is( model_err , models.ErrLabelNotFound ):
		refused = refuse( fiber.StatusNotFound , "label_not_found" )
	case errors.Is( model_err , models.ErrMirrored ):
		refused = refuse( fiber.StatusConflict , "card_mirrored" )
	case errors.Is( model_err , models.ErrLinkNotFound ):
		refused = refuse( fiber.StatusNotFound , "link_not_found" )
	case errors.Is( model_err , models.ErrItemNotFound ):
		refused = refuse( fiber.StatusNotFound , "item_not_found" )
	case errors.Is( model_err , models.ErrQuickShareOff ):
		refused = refuse( fiber.StatusForbidden , "quick_share_off" )
	case errors.Is( model_err , models.ErrCardArchived ):
		refused = refuse( fiber.StatusBadRequest , "card_archived" )
	case errors.Is( model_err , models.ErrShareLinkNotFound ):
		refused = refuse( fiber.StatusNotFound , "share_link_not_found" )
	case errors.Is( model_err , models.ErrBoardNotInTrash ):
		refused = refuse( fiber.StatusNotFound , "board_not_found" )
	case errors.Is( model_err , models.ErrNotInTrash ):
		refused = refuse( fiber.StatusNotFound , "card_not_found" )
	case errors.Is( model_err , models.ErrFolderNotFound ):
		refused = refuse( fiber.StatusNotFound , "folder_not_found" )
	case errors.Is( model_err , models.ErrFolderDepth ):
		refused = refuse( fiber.StatusBadRequest , "folder_too_deep" )
	case errors.Is( model_err , db.ErrNotFound ):
		refused = refuse( fiber.StatusNotFound , "not_found" )
	default:
		refused = refuse( fiber.StatusInternalServerError , "internal error" )
	}
	return
}
