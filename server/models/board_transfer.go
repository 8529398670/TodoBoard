package models

import (
	errors "errors"
	sort "sort"

	db "todoboard/server/db"
	encryption "todoboard/server/encryption"
)

// Moving an account's boards to another instance (spec AUTH-87, AUTH-89).
// Boards are never copied inside one instance (board.go), but they move with
// their owner, by the house rule:
//
//   - a board the account owns and nobody else is on moves: it is exported,
//     imported as the account's in the target, and removed at the source by
//     leftBoards;
//   - a board the account owns that others are members of is copied for it:
//     exported and imported the same way, but the original stays at the
//     source and leftBoards hands it to its heir (boardHeirTx);
//   - a board someone else owns stays, and so do single cards shared with the
//     account (shared_cards).
//
// What goes with a board: its lists and labels (inside the record), its
// cards, its trash, card pictures and product photos, comments, and the
// account's own row for it (user_boards: collapsed columns, icons, its own
// archive). Card links go only where both cards are on boards that move.
// Members, card shares, assignees other than the account, share links (they
// are credentials), the reminder ledger (notify_sent) and Google Calendar
// links stay behind.
//
// The parts that read boards' new ids (board_notifications, folders) are
// registered after boards, and find them in the IDMap under "boards" and
// "cards".

// Kinds of line in parts/boards.jsonl.
const (
	boardLineBoard        = "board"
	boardLineCard         = "card"
	boardLineTrash        = "trash"
	boardLineCardImage    = "card_image"
	boardLineProductImage = "product_image"
	boardLineComment      = "comment"
	boardLineLink         = "link"
)

// boardLine is one line of parts/boards.jsonl. Kind says which of the other
// fields is set. A board comes first, then what belongs to it; the links
// come after every board.
type boardLine struct {
	Kind    string        `json:"kind"`
	Board   *Board        `json:"board,omitempty"`
	Ref     *BoardRef     `json:"ref,omitempty"`
	Card    *Card         `json:"card,omitempty"`
	BoardID uint64        `json:"board_id,omitempty"`
	CardID  uint64        `json:"card_id,omitempty"`
	Image   *ProductImage `json:"image,omitempty"`
	Comment *Comment      `json:"comment,omitempty"`
	Link    *CardLink     `json:"link,omitempty"`
}

// ownedBoardsTx is every board user owns, trashed ones too, by id.
func ownedBoardsTx( tx *db.Tx , user_id uint64 ) ( boards []*Board , err error ) {
	boards = []*Board{}
	err = tx.ForEach( db.BucketBoards , func() any { return &Board{} } , func( _ []byte , item any ) bool {
		if board := item.( *Board ); board.OwnerID == user_id {
			normalizeBoard( board )
			boards = append( boards , board )
		}
		return true
	} )
	sort.Slice( boards , func( i int , j int ) bool { return boards[ i ].ID < boards[ j ].ID } )
	return
}

// boardHeirTx is who takes a board over when its owner, leaving_id, moves
// away: the member with the highest board role (editor before viewer), an
// enabled account before a disabled one, then the oldest account (lowest
// id) -- TodoBoard keeps no date for joining a board, and the oldest account
// is the nearest to "longest-standing". 0 when no other member is an
// account that still exists: the board is the owner's alone.
func boardHeirTx( tx *db.Tx , board *Board , leaving_id uint64 ) ( heir_id uint64 , err error ) {
	type candidate struct {
		id      uint64
		editor  bool
		enabled bool
	}
	found := []candidate{}
	for member_id , role := range board.Members {
		if member_id == leaving_id || member_id == board.OwnerID { continue }
		user := &User{}
		get_err := tx.Get( db.BucketUsers , encryption.Uint64ToBytes( member_id ) , user )
		if errors.Is( get_err , db.ErrNotFound ) { continue }
		if get_err != nil {
			err = get_err
			return
		}
		found = append( found , candidate{ id: member_id , editor: role == BoardRoleEditor , enabled: user.Disabled() == false } )
	}
	sort.Slice( found , func( i int , j int ) bool {
		if found[ i ].enabled != found[ j ].enabled { return found[ i ].enabled }
		if found[ i ].editor != found[ j ].editor { return found[ i ].editor }
		return found[ i ].id < found[ j ].id
	} )
	if len( found ) > 0 { heir_id = found[ 0 ].id }
	return
}

// exportBoards writes every board user owns, with what belongs to it, then
// the links between cards on those boards.
func exportBoards( tx *db.Tx , user *User , out *PartWriter ) ( err error ) {
	boards , err := ownedBoardsTx( tx , user.ID )
	if err != nil { return }
	moving := map[uint64]bool{}
	for _ , board := range boards { moving[ board.ID ] = true }
	for _ , board := range boards {
		if err = exportBoard( tx , user , board , out ); err != nil { return }
	}
	links := []*CardLink{}
	err = tx.ForEach( db.BucketCardLinks , func() any { return &CardLink{} } , func( _ []byte , item any ) bool {
		if link := item.( *CardLink ); moving[ link.A.BoardID ] && moving[ link.B.BoardID ] { links = append( links , link ) }
		return true
	} )
	if err != nil { return }
	sort.Slice( links , func( i int , j int ) bool { return links[ i ].ID < links[ j ].ID } )
	for _ , link := range links {
		if err = out.Write( &boardLine{ Kind: boardLineLink , Link: link } ); err != nil { return }
	}
	return
}

// exportBoard writes one board and what belongs to it. What is about other
// people is left out here, so it never reaches the bundle: the members,
// card shares, other assignees, and who wrote others' comments (their name
// stays on the comment, as it reads).
func exportBoard( tx *db.Tx , user *User , board *Board , out *PartWriter ) ( err error ) {
	record := *board
	record.Members = map[uint64]string{}
	ref := &BoardRef{}
	if get_err := tx.Get( db.BucketUserBoards , db.Key( user.ID , board.ID ) , ref ); get_err != nil && errors.Is( get_err , db.ErrNotFound ) == false {
		err = get_err
		return
	}
	if err = out.Write( &boardLine{ Kind: boardLineBoard , Board: &record , Ref: ref } ); err != nil { return }
	for _ , bucket := range []string{ db.BucketCards , db.BucketTrash } {
		kind := boardLineCard
		if bucket == db.BucketTrash { kind = boardLineTrash }
		cards := []*Card{}
		err = tx.ForEachPrefix( bucket , db.Key( board.ID ) , func() any { return &Card{} } , func( _ []byte , item any ) bool {
			cards = append( cards , item.( *Card ) )
			return true
		} )
		if err != nil { return }
		for _ , card := range cards {
			card.SharedWith = map[uint64]string{}
			kept := []uint64{}
			for _ , id := range card.Assignees {
				if id == user.ID { kept = append( kept , id ) }
			}
			card.Assignees = kept
			if card.CreatedBy != user.ID { card.CreatedBy = 0 }
			if err = out.Write( &boardLine{ Kind: kind , Card: card } ); err != nil { return }
		}
	}
	for _ , bucket := range []string{ db.BucketCardImages , db.BucketProductImages } {
		kind := boardLineCardImage
		if bucket == db.BucketProductImages { kind = boardLineProductImage }
		lines := []*boardLine{}
		err = tx.ForEachPrefix( bucket , db.Key( board.ID ) , func() any { return &ProductImage{} } , func( key []byte , item any ) bool {
			lines = append( lines , &boardLine{ Kind: kind , BoardID: board.ID , CardID: encryption.BytesToUint64( key[ 8:16 ] ) , Image: item.( *ProductImage ) } )
			return true
		} )
		if err != nil { return }
		for _ , line := range lines {
			if err = out.Write( line ); err != nil { return }
		}
	}
	comments := []*Comment{}
	err = tx.ForEachPrefix( db.BucketComments , db.Key( board.ID ) , func() any { return &Comment{} } , func( _ []byte , item any ) bool {
		comments = append( comments , item.( *Comment ) )
		return true
	} )
	if err != nil { return }
	for _ , comment := range comments {
		if comment.AuthorID != user.ID { comment.AuthorID = 0 }
		if err = out.Write( &boardLine{ Kind: boardLineComment , Comment: comment } ); err != nil { return }
	}
	return
}

// boardsImport is what importBoards keeps between lines.
type boardsImport struct {
	tx      *db.Tx
	user    *User
	ids     *IDMap
	options CopyOptions
	report  *PartReport
	// existing is the titles of the boards user already owns, taken those
	// and the titles given so far.
	existing map[string]bool
	taken    map[string]bool
	// from is each imported board's owner in the bundle, by its new id:
	// whose ids on it are the account's.
	from map[uint64]uint64
}

// importBoards makes each board in the bundle a new board of user's, with
// new ids for it and its cards (recorded in the IDMap as "boards" and
// "cards"), user its only owner and member, and every reference between
// them rewritten. Counted by board; a board left out under skip leaves
// everything of it out.
func importBoards( tx *db.Tx , user *User , in *PartReader , ids *IDMap , options CopyOptions ) ( report PartReport , err error ) {
	state := &boardsImport{ tx: tx , user: user , ids: ids , options: options , report: &report , existing: map[string]bool{} , taken: map[string]bool{} , from: map[uint64]uint64{} }
	owned , err := ownedBoardsTx( tx , user.ID )
	if err != nil { return }
	for _ , board := range owned {
		state.existing[ nameKey( board.Title ) ] = true
		state.taken[ nameKey( board.Title ) ] = true
	}
	line := &boardLine{}
	for in.Next( line ) {
		switch line.Kind {
		case boardLineBoard:
			err = state.board( line )
		case boardLineCard , boardLineTrash:
			err = state.card( line )
		case boardLineCardImage , boardLineProductImage:
			err = state.image( line )
		case boardLineComment:
			err = state.comment( line )
		case boardLineLink:
			err = state.link( line )
		default:
			err = BadBundle( "a line of parts/boards.jsonl has no kind this app knows" )
		}
		if err != nil { return }
	}
	return
}

func ( state *boardsImport ) board( line *boardLine ) ( err error ) {
	if line.Board == nil { return BadBundle( "a board line of parts/boards.jsonl has no board" ) }
	board := line.Board
	normalizeBoard( board )
	title , ok := cleanTitle( board.Title , 120 )
	if ok == false { return BadBundle( "a board in parts/boards.jsonl has no title" ) }
	if state.existing[ nameKey( title ) ] {
		state.report.Clash( title )
		if state.options.OnNameClash == ClashSkip {
			state.report.Skipped++
			return
		}
		title = state.options.SuffixedName( title , 120 , func( candidate string ) bool { return state.taken[ nameKey( candidate ) ] } )
	}
	state.taken[ nameKey( title ) ] = true
	id , err := state.tx.NextSequence( db.BucketBoards )
	if err != nil { return }
	old_id , old_owner := board.ID , board.OwnerID
	board.ID , board.Title , board.OwnerID , board.Members = id , title , state.user.ID , map[uint64]string{}
	if board.DeletedAt != nil && board.DeletedBy == old_owner {
		board.DeletedBy = state.user.ID
	} else if board.DeletedAt != nil {
		board.DeletedBy = 0
	}
	// A new slug in the target: the board's own when it is free there, else
	// the next free one after it.
	base := board.Slug
	if ValidSlug( base ) == false { base = Slugify( title ) }
	board.Slug = ""
	if err = claimFreeSlugTx( state.tx , board , base ); err != nil { return }
	if err = state.tx.Put( db.BucketBoards , boardKey( id ) , board ); err != nil { return }
	// The account's own row: filed by the folders part, synced to no
	// calendar (Google links stay behind).
	ref := &BoardRef{}
	if line.Ref != nil { ref = line.Ref }
	ref.Role , ref.Folder , ref.GoogleSync = BoardRoleOwner , 0 , false
	if err = state.tx.Put( db.BucketUserBoards , db.Key( state.user.ID , id ) , ref ); err != nil { return }
	state.ids.SetID( "boards" , old_id , id )
	state.from[ id ] = old_owner
	state.report.Copied++
	return
}

// card puts a card, or a card in the board's trash, under a new id. Cards
// of a board that was left out are left out too.
func ( state *boardsImport ) card( line *boardLine ) ( err error ) {
	if line.Card == nil { return BadBundle( "a card line of parts/boards.jsonl has no card" ) }
	card := line.Card
	board_id , found := state.ids.GetID( "boards" , card.BoardID )
	if found == false { return }
	id , err := state.tx.NextSequence( db.BucketCards )
	if err != nil { return }
	old_id , old_owner := card.ID , state.from[ board_id ]
	normalizeCard( card )
	card.ID , card.BoardID = id , board_id
	card.SharedWith = map[uint64]string{}
	kept := []uint64{}
	for _ , assignee := range card.Assignees {
		if assignee == old_owner { kept = append( kept , state.user.ID ) }
	}
	card.Assignees = kept
	if card.CreatedBy == old_owner { card.CreatedBy = state.user.ID } else { card.CreatedBy = 0 }
	// Its links are made again by the link lines, which set this back.
	card.Mirror = MirrorNone
	bucket := db.BucketCards
	if line.Kind == boardLineTrash { bucket = db.BucketTrash }
	if err = state.tx.Put( bucket , cardKey( board_id , id ) , card ); err != nil { return }
	state.ids.SetID( "cards" , old_id , id )
	return
}

// image puts a card's picture or product photo under the card's new key,
// sealed as any other record of the target is.
func ( state *boardsImport ) image( line *boardLine ) ( err error ) {
	if line.Image == nil { return BadBundle( "an image line of parts/boards.jsonl has no image" ) }
	if line.Kind == boardLineCardImage && len( line.Image.Data ) > MaxCardImageBytes { return BadBundle( "a card picture in parts/boards.jsonl is too large" ) }
	board_id , board_found := state.ids.GetID( "boards" , line.BoardID )
	card_id , card_found := state.ids.GetID( "cards" , line.CardID )
	if board_found == false || card_found == false { return }
	bucket := db.BucketCardImages
	if line.Kind == boardLineProductImage { bucket = db.BucketProductImages }
	err = state.tx.Put( bucket , cardKey( board_id , card_id ) , line.Image )
	return
}

func ( state *boardsImport ) comment( line *boardLine ) ( err error ) {
	if line.Comment == nil { return BadBundle( "a comment line of parts/boards.jsonl has no comment" ) }
	comment := line.Comment
	board_id , board_found := state.ids.GetID( "boards" , comment.BoardID )
	card_id , card_found := state.ids.GetID( "cards" , comment.CardID )
	if board_found == false || card_found == false { return }
	id , err := state.tx.NextSequence( db.BucketComments )
	if err != nil { return }
	if comment.AuthorID != 0 && comment.AuthorID == state.from[ board_id ] { comment.AuthorID = state.user.ID } else { comment.AuthorID = 0 }
	comment.ID , comment.BoardID , comment.CardID = id , board_id , card_id
	err = state.tx.Put( db.BucketComments , commentKey( board_id , card_id , id ) , comment )
	return
}

// link ties two imported cards again, keeping the link's mode and who made
// it, and gives both their mirror state back. A link one of whose cards
// was left out is left out.
func ( state *boardsImport ) link( line *boardLine ) ( err error ) {
	if line.Link == nil { return BadBundle( "a link line of parts/boards.jsonl has no link" ) }
	link := line.Link
	if link.Mode != MirrorOneWay && link.Mode != MirrorTwoWay { return BadBundle( "a card link in parts/boards.jsonl has no mode this app knows" ) }
	ends := []CardEnd{}
	for _ , end := range []CardEnd{ link.A , link.B } {
		board_id , board_found := state.ids.GetID( "boards" , end.BoardID )
		card_id , card_found := state.ids.GetID( "cards" , end.CardID )
		if board_found == false || card_found == false { return }
		ends = append( ends , CardEnd{ BoardID: board_id , CardID: card_id } )
	}
	id , err := state.tx.NextSequence( db.BucketCardLinks )
	if err != nil { return }
	made := &CardLink{ ID: id , A: ends[ 0 ] , B: ends[ 1 ] , Mode: link.Mode , CreatedBy: link.CreatedBy , CreatedAt: link.CreatedAt }
	if err = state.tx.Put( db.BucketCardLinks , linkKey( id ) , made ); err != nil { return }
	for _ , end := range ends {
		if err = state.tx.Put( db.BucketCardLinkRefs , linkRefKey( end , id ) , &cardLinkRef{ LinkID: id } ); err != nil { return }
	}
	// As refreshMirrorTx, but without touching the board: it is new, and
	// may be in the trash, where touchBoardTx would not find it.
	for _ , end := range ends {
		card , get_err := getCardTx( state.tx , end.BoardID , end.CardID )
		if get_err != nil { continue }
		links , links_err := linksOfTx( state.tx , end )
		if links_err != nil {
			err = links_err
			return
		}
		card.Mirror = mirrorState( end , links )
		if err = state.tx.Put( db.BucketCards , cardKey( end.BoardID , end.CardID ) , card ); err != nil { return }
	}
	return
}

// leftBoards removes at the source what exportBoards carried, inside the
// delete's transaction: a board the account owned alone goes, with
// everything of it; one others are on passes to its heir (boardHeirTx),
// who keeps their own row for it (folder, icons) as owner. The plain
// delete's removeBoardAccessTx runs after this and finds no board the
// account still owns: it only takes the account off the boards that stay.
func leftBoards( tx *db.Tx , user *User ) ( err error ) {
	boards , err := ownedBoardsTx( tx , user.ID )
	if err != nil { return }
	for _ , board := range boards {
		heir_id , heir_err := boardHeirTx( tx , board , user.ID )
		if heir_err != nil {
			err = heir_err
			return
		}
		if heir_id == 0 {
			if err = deleteBoardTx( tx , board.ID ); err != nil { return }
			continue
		}
		board.OwnerID = heir_id
		delete( board.Members , heir_id )
		ref := &BoardRef{}
		if get_err := tx.Get( db.BucketUserBoards , db.Key( heir_id , board.ID ) , ref ); get_err != nil && errors.Is( get_err , db.ErrNotFound ) == false {
			err = get_err
			return
		}
		ref.Role = BoardRoleOwner
		if err = tx.Put( db.BucketUserBoards , db.Key( heir_id , board.ID ) , ref ); err != nil { return }
		if err = putBoardTx( tx , board ); err != nil { return }
	}
	return
}

// ---------------------------------------------------------------------------
// board_notifications
// ---------------------------------------------------------------------------

// exportBoardNotifications writes the account's own notification settings
// for the boards that move with it (those it owns) and their cards.
func exportBoardNotifications( tx *db.Tx , user *User , out *PartWriter ) ( err error ) {
	boards , err := ownedBoardsTx( tx , user.ID )
	if err != nil { return }
	moving := map[uint64]bool{}
	for _ , board := range boards { moving[ board.ID ] = true }
	subscriptions := []*Subscription{}
	err = tx.ForEachPrefix( db.BucketSubscriptions , db.Key( user.ID ) , func() any { return &Subscription{} } , func( _ []byte , item any ) bool {
		if sub := item.( *Subscription ); moving[ sub.BoardID ] { subscriptions = append( subscriptions , sub ) }
		return true
	} )
	if err != nil { return }
	for _ , sub := range subscriptions {
		if err = out.Write( sub ); err != nil { return }
	}
	return
}

// importBoardNotifications puts each setting on the board's (and card's)
// new id. One whose board or card did not arrive is skipped.
func importBoardNotifications( tx *db.Tx , user *User , in *PartReader , ids *IDMap , options CopyOptions ) ( report PartReport , err error ) {
	sub := &Subscription{}
	for in.Next( sub ) {
		if sub.Kind != subscriptionBoard && sub.Kind != subscriptionCard && sub.Kind != subscriptionAlerts { return report , BadBundle( "a notification setting in parts/board_notifications.jsonl has no kind this app knows" ) }
		board_id , found := ids.GetID( "boards" , sub.BoardID )
		card_id := uint64( 0 )
		if found && sub.Kind != subscriptionBoard { card_id , found = ids.GetID( "cards" , sub.CardID ) }
		if found == false {
			report.Skipped++
			continue
		}
		made := &Subscription{ UserID: user.ID , Kind: sub.Kind , BoardID: board_id , CardID: card_id , Events: sub.Events , Alerts: sub.Alerts }
		if err = tx.Put( db.BucketSubscriptions , subscriptionKey( user.ID , made.Kind , board_id , card_id ) , made ); err != nil { return }
		report.Copied++
	}
	return
}

// leftBoardNotifications removes every setting of the account's. The plain
// delete does the same (removeBoardAccessTx); this says so for a move.
func leftBoardNotifications( tx *db.Tx , user *User ) ( err error ) {
	_ , err = tx.DeletePrefix( db.BucketSubscriptions , db.Key( user.ID ) )
	return
}

// ---------------------------------------------------------------------------
// folders
// ---------------------------------------------------------------------------

// folderLine is a folder and the boards the account filed in it.
type folderLine struct {
	Folder
	Boards []uint64 `json:"boards"`
}

func exportFolders( tx *db.Tx , user *User , out *PartWriter ) ( err error ) {
	folders , err := listFoldersTx( tx , user.ID )
	if err != nil { return }
	filed := map[uint64][]uint64{}
	err = tx.ForEachPrefix( db.BucketUserBoards , db.Key( user.ID ) , func() any { return &BoardRef{} } , func( key []byte , item any ) bool {
		if ref := item.( *BoardRef ); ref.Folder != 0 { filed[ ref.Folder ] = append( filed[ ref.Folder ] , encryption.BytesToUint64( key[ 8:16 ] ) ) }
		return true
	} )
	if err != nil { return }
	for _ , folder := range folders {
		boards := filed[ folder.ID ]
		if boards == nil { boards = []uint64{} }
		if err = out.Write( &folderLine{ Folder: *folder , Boards: boards } ); err != nil { return }
	}
	return
}

// importFolders makes each folder a new one of user's, inside its parent's
// new id, and files in it the boards that arrived; a board that stayed at
// the source drops out. Names clash with user's own folders: merge files
// into the folder of that name, suffix renames, skip leaves the folder out
// (its boards unfiled, the folders in it at its parent's place, or the
// top).
func importFolders( tx *db.Tx , user *User , in *PartReader , ids *IDMap , options CopyOptions ) ( report PartReport , err error ) {
	existing , err := listFoldersTx( tx , user.ID )
	if err != nil { return }
	by_name := map[string]uint64{}
	taken := map[string]bool{}
	for _ , folder := range existing {
		by_name[ nameKey( folder.Name ) ] = folder.ID
		taken[ nameKey( folder.Name ) ] = true
	}
	lines := []*folderLine{}
	line := &folderLine{}
	for in.Next( line ) {
		copied := *line
		lines = append( lines , &copied )
	}
	if in.Err() != nil { return }
	// Every folder's new id first, so a folder can point at a parent that
	// comes after it.
	made := map[uint64]uint64{}
	parent_of := map[uint64]uint64{}
	count := len( existing )
	fresh := []*folderLine{}
	for _ , each := range lines {
		name , ok := cleanTitle( each.Name , 80 )
		if ok == false { return report , BadBundle( "a folder in parts/folders.jsonl has no name" ) }
		parent_of[ each.ID ] = each.Parent
		if into , clash := by_name[ nameKey( name ) ]; clash {
			report.Clash( name )
			switch options.OnNameClash {
			case ClashSkip:
				report.Skipped++
				continue
			case ClashMerge:
				made[ each.ID ] = into
				report.Merged++
				continue
			}
			name = options.SuffixedName( name , 80 , func( candidate string ) bool { return taken[ nameKey( candidate ) ] } )
		}
		if count >= maxFoldersPerUser {
			report.Skipped++
			continue
		}
		taken[ nameKey( name ) ] = true
		id , seq_err := tx.NextSequence( db.BucketFolders )
		if seq_err != nil {
			err = seq_err
			return
		}
		made[ each.ID ] = id
		each.Name = name
		fresh = append( fresh , each )
		count++
	}
	// A parent that was left out is passed over for its own parent.
	parentOf := func( old uint64 ) ( new uint64 ) {
		for steps := 0; old != 0 && steps <= len( lines ); steps++ {
			if id , found := made[ old ]; found { return id }
			old = parent_of[ old ]
		}
		return
	}
	for _ , each := range fresh {
		folder := each.Folder
		folder.ID , folder.Parent = made[ each.ID ] , parentOf( each.Parent )
		if err = tx.Put( db.BucketFolders , folderKey( user.ID , folder.ID ) , &folder ); err != nil { return }
		report.Copied++
	}
	for _ , each := range lines {
		folder_id , found := made[ each.ID ]
		if found == false { continue }
		for _ , old_board := range each.Boards {
			board_id , moved := ids.GetID( "boards" , old_board )
			if moved == false { continue }
			ref := &BoardRef{}
			if tx.Get( db.BucketUserBoards , db.Key( user.ID , board_id ) , ref ) != nil { continue }
			ref.Folder = folder_id
			if err = tx.Put( db.BucketUserBoards , db.Key( user.ID , board_id ) , ref ); err != nil { return }
		}
	}
	return
}

// leftFolders removes the account's folders. The plain delete does the
// same; this says so for a move.
func leftFolders( tx *db.Tx , user *User ) ( err error ) {
	_ , err = tx.DeletePrefix( db.BucketFolders , db.Key( user.ID ) )
	return
}

// ---------------------------------------------------------------------------
// preferences
// ---------------------------------------------------------------------------

// exportUserPrefs writes the account's preferences, when it saved any,
// without the Pushover user key and device: a part never carries a secret
// (AUTH-81), and the bundle may pass through a relay. The person enters it
// again in the target.
func exportUserPrefs( tx *db.Tx , user *User , out *PartWriter ) ( err error ) {
	prefs := &UserPrefs{}
	err = tx.Get( db.BucketUserPrefs , encryption.Uint64ToBytes( user.ID ) , prefs )
	if errors.Is( err , db.ErrNotFound ) {
		err = nil
		return
	}
	if err != nil { return }
	prefs.PushoverUserKey , prefs.PushoverDevice = "" , ""
	err = out.Write( prefs )
	return
}

// importUserPrefs takes them only into an account that has saved none of
// its own, as a copy does.
func importUserPrefs( tx *db.Tx , user *User , in *PartReader , ids *IDMap , options CopyOptions ) ( report PartReport , err error ) {
	prefs := &UserPrefs{}
	for in.Next( prefs ) {
		get_err := tx.Get( db.BucketUserPrefs , encryption.Uint64ToBytes( user.ID ) , &UserPrefs{} )
		if get_err == nil {
			report.Skipped++
			continue
		}
		if errors.Is( get_err , db.ErrNotFound ) == false {
			err = get_err
			return
		}
		prefs.PushoverUserKey , prefs.PushoverDevice = "" , ""
		if prefs.Validate() != nil { return report , BadBundle( "the preferences in parts/preferences.jsonl are not valid" ) }
		if err = tx.Put( db.BucketUserPrefs , encryption.Uint64ToBytes( user.ID ) , prefs ); err != nil { return }
		report.Copied++
	}
	return
}

func leftUserPrefs( tx *db.Tx , user *User ) ( err error ) {
	err = tx.Delete( db.BucketUserPrefs , encryption.Uint64ToBytes( user.ID ) )
	if errors.Is( err , db.ErrNotFound ) { err = nil }
	return
}
