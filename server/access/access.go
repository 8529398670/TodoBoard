// Package access is the only place that decides what someone may do with a
// board or a card. Every board and card handler asks here; none of them looks
// at roles, members, or share links itself. One function to audit is the
// point -- the same reason all crypto lives in server/encryption.
//
// There are two kinds of caller and they meet here:
//
//   - a signed-in user (a session or an API key, which server/security has
//     already turned into one account), whose rights come from the board's
//     owner and member list and from cards shared with them directly, and
//   - a guest holding a share link, whose rights are exactly what the link
//     says and never more: a link can be "view" or "edit", for the whole
//     board, one column, or one card, and it can never manage the board.
//
// App admins get nothing extra. Admin rights in this app decide who may sign
// in, not whose boards they may read.
//
// A signed-in user reached through an API key may also be held to some boards
// (models.APIKey.AllowsBoard). That limit is checked before anything else
// here: outside it the key has no rights at all, whatever the account has.
package access

import (
	db "todoboard/server/db"
	models "todoboard/server/models"
)

type Level int

const (
	None   Level = iota
	View         // read
	Edit         // change content
	Manage       // members, share links, deleting the board: the owner only
)

func ( level Level ) String() ( result string ) {
	switch level {
	case View:
		result = "view"
	case Edit:
		result = "edit"
	case Manage:
		result = "manage"
	default:
		result = "none"
	}
	return
}

// Principal is who is asking. Exactly one of UserID and Share is set.
type Principal struct {
	UserID uint64
	Share  *models.ShareLink
	// Key is the API key behind a signed-in user, nil for a browser session.
	// Its board limit narrows what the account can do; it never adds to it.
	Key *models.APIKey
	// Name is what an edit is attributed to: the account's display name, or
	// what a guest typed, marked as a guest by the caller.
	Name string
	// Store is the one database the request this principal came from is
	// bound to: its own instance's (security.StoreFrom). Everything done for
	// the principal reads and writes it, never another.
	Store *db.Store
	// ReadOnly is a viewer: an account with the viewer role, or someone
	// looking through a view link. They see what the account sees and change
	// nothing, so every level stops at View, and the board page shows no
	// controls that would only answer 403 view_only.
	ReadOnly bool
}

func ( principal *Principal ) IsGuest() ( result bool ) {
	result = principal.Share != nil
	return
}

// KeyAllows reports whether the principal's API key, if any, may touch this
// board. Code that reaches a board without going through Board, List or Card
// must ask this itself.
func KeyAllows( principal *Principal , board_id uint64 ) ( result bool ) {
	result = principal != nil && principal.Key.AllowsBoard( board_id )
	return
}

// LinkUsable reports whether a share link works on this board right now:
// live, for this board, and if it is a quick link, on a board that allows
// them. Every question below about a link starts here.
func LinkUsable( link *models.ShareLink , board *models.Board ) ( result bool ) {
	if link == nil || board == nil || link.BoardID != board.ID || link.Live() == false { return }
	result = link.Quick == false || board.AllowQuickShare
	return
}

// QuickLink reports whether the principal is a guest on a quick link, who is
// shown the one card and nothing of the board around it.
func QuickLink( principal *Principal ) ( result bool ) {
	result = principal != nil && principal.Share != nil && principal.Share.Quick
	return
}

func modeLevel( mode string ) ( level Level ) {
	switch mode {
	case models.ModeEdit:
		level = Edit
	case models.ModeView , models.ModeComment:
		level = View
	}
	return
}

// CanComment reports whether the principal may post comments on this card:
// anyone who can edit it, and anyone who reads it through a comment link or
// a card shared with them to comment on. A member who is a viewer, a view
// link and a card's public link read comments but post none.
func CanComment( principal *Principal , board *models.Board , card *models.Card ) ( result bool ) {
	if board == nil || board.Archived() { return false }
	level := Card( principal , board , card )
	if level >= Edit { return true }
	if level < View || QuickLink( principal ) { return false }
	if link := principal.Share; link != nil {
		result = link.Mode == models.ModeComment
		return
	}
	result = card.SharedWith[ principal.UserID ] == models.ModeComment
	return
}

// CommentName is what a comment from this principal is signed with, and
// whether they may post at all: a guest who gave no name only on a board
// that allows anonymous comments.
func CommentName( principal *Principal , board *models.Board ) ( name string , ok bool ) {
	name = principal.Name
	ok = principal.IsGuest() == false || name != "guest:" || board.AllowAnonComments
	return
}

// Board is the principal's level on the board as a whole: lists, every card,
// board settings. Someone with access to a single column or card only gets
// None here -- see List and Card.
//
// A board its owner archived for everyone is read-only: Board, List and Card
// all stop at View until it is unarchived. Owner says who may do that.
func Board( principal *Principal , board *models.Board ) ( level Level ) {
	level = boardLevel( principal , board )
	level = readOnlyIfArchived( board , level )
	level = readOnlyForViewer( principal , level )
	return
}

func readOnlyForViewer( principal *Principal , level Level ) ( result Level ) {
	result = level
	if principal != nil && principal.ReadOnly && result > View { result = View }
	return
}

func readOnlyIfArchived( board *models.Board , level Level ) ( result Level ) {
	result = level
	if board != nil && board.Archived() && result > View { result = View }
	return
}

// Owner reports whether the principal is the board's owner, signed in or on
// one of their own API keys -- never a share link -- whether or not the board
// is archived. It is the check for what still works on an archived board:
// unarchiving it and moving it to the trash.
func Owner( principal *Principal , board *models.Board ) ( result bool ) {
	result = boardLevel( principal , board ) == Manage && principal.Share == nil && principal.ReadOnly == false
	return
}

func boardLevel( principal *Principal , board *models.Board ) ( level Level ) {
	if principal == nil || board == nil { return }
	if KeyAllows( principal , board.ID ) == false { return }
	if principal.Share != nil {
		link := principal.Share
		if link.CardID != 0 || link.ListID != 0 || LinkUsable( link , board ) == false { return }
		level = modeLevel( link.Mode )
		// A link that shows only some columns reads the board's shape but
		// changes nothing board-wide: its edit rights are per column (List).
		if link.Restricted() && level > View { level = View }
		return
	}
	switch board.RoleOf( principal.UserID ) {
	case models.BoardRoleOwner:
		level = Manage
	case models.BoardRoleEditor:
		level = Edit
	case models.BoardRoleViewer:
		level = View
	}
	return
}

// List is the principal's level on one column: their board-wide level (capped
// at Edit), or what a column link grants on its own column. Edit here means
// adding, editing, reordering, archiving and deleting cards in that column --
// not renaming or removing the column itself, which stays a board edit.
func List( principal *Principal , board *models.Board , list_id uint64 ) ( level Level ) {
	if principal == nil || board == nil || board.List( list_id ) == nil { return }
	if KeyAllows( principal , board.ID ) == false { return }
	if HiddenList( principal , board , list_id ) { return }
	level = Board( principal , board )
	if level > Edit { level = Edit }
	if link := principal.Share; link != nil && LinkUsable( link , board ) {
		if link.ListID == list_id || ( link.Restricted() && link.Shows( list_id ) ) {
			if direct := modeLevel( link.Mode ); direct > level { level = direct }
		}
	}
	level = readOnlyIfArchived( board , level )
	level = readOnlyForViewer( principal , level )
	return
}

// HiddenList reports whether the principal holds a board link that shows
// this column's title but not its cards.
func HiddenList( principal *Principal , board *models.Board , list_id uint64 ) ( result bool ) {
	if principal == nil || principal.Share == nil || board == nil { return }
	link := principal.Share
	if link.CardID != 0 || link.ListID != 0 || LinkUsable( link , board ) == false { return }
	result = link.Shows( list_id ) == false
	return
}

// Card is the principal's level on one card: the better of their board-wide
// level (capped at Edit -- managing is a board thing), anything a column link
// grants on the card's column, and anything granted on this card alone.
func Card( principal *Principal , board *models.Board , card *models.Card ) ( level Level ) {
	if principal == nil || board == nil || card == nil || card.BoardID != board.ID { return }
	// Here as well as in Board: a card shared directly is granted below
	// without Board's say.
	if KeyAllows( principal , board.ID ) == false { return }
	if HiddenList( principal , board , card.ListID ) { return }
	level = Board( principal , board )
	if level > Edit { level = Edit }
	var direct Level
	if principal.Share != nil {
		link := principal.Share
		if LinkUsable( link , board ) && ( link.CardID == card.ID || ( link.ListID != 0 && link.ListID == card.ListID ) || ( link.Restricted() && link.Shows( card.ListID ) ) ) {
			direct = modeLevel( link.Mode )
		}
	} else {
		direct = modeLevel( card.SharedWith[ principal.UserID ] )
	}
	if direct > level { level = direct }
	level = readOnlyIfArchived( board , level )
	level = readOnlyForViewer( principal , level )
	return
}

// CardOnly reports whether the principal reaches this board only through one
// or more individual cards, which decides how much of the board they are
// shown.
func CardOnly( principal *Principal , board *models.Board ) ( result bool ) {
	result = Board( principal , board ) == None && ListOnly( principal , board ) == 0
	return
}

// ListOnly is the column a column link confines its holder to, or 0.
func ListOnly( principal *Principal , board *models.Board ) ( list_id uint64 ) {
	if principal == nil || principal.Share == nil || board == nil { return }
	link := principal.Share
	if link.ListID == 0 || LinkUsable( link , board ) == false || board.List( link.ListID ) == nil { return }
	list_id = link.ListID
	return
}
