package access

import (
	testing "testing"
	time "time"

	models "todoboard/server/models"
)

// The whole permission table from the plan, row by row. If a row here
// changes, it should be because the rules changed on purpose.
func TestKeyBoardLimit( t *testing.T ) {
	board := &models.Board{ ID: 1 , OwnerID: 10 , Lists: []*models.List{ { ID: 7 } } }
	// Shared straight to user 13, who is not on the board: the grant Board
	// never sees, so the limit has to hold in Card as well.
	card := &models.Card{ ID: 5 , BoardID: 1 , ListID: 7 , SharedWith: map[uint64]string{ 13: models.ModeEdit } }

	type row struct {
		name  string
		key   *models.APIKey
		user  uint64
		board Level
		list  Level
		card  Level
	}
	rows := []row{
		{ "no key" , nil , 10 , Manage , Edit , Edit },
		{ "key, no limit" , &models.APIKey{} , 10 , Manage , Edit , Edit },
		{ "only this board" , &models.APIKey{ BoardAccess: models.BoardAccessOnly , BoardIDs: []uint64{ 1 } } , 10 , Manage , Edit , Edit },
		{ "only another board" , &models.APIKey{ BoardAccess: models.BoardAccessOnly , BoardIDs: []uint64{ 2 } } , 10 , None , None , None },
		{ "only nothing" , &models.APIKey{ BoardAccess: models.BoardAccessOnly } , 10 , None , None , None },
		{ "except this board" , &models.APIKey{ BoardAccess: models.BoardAccessExcept , BoardIDs: []uint64{ 1 } } , 10 , None , None , None },
		{ "except another board" , &models.APIKey{ BoardAccess: models.BoardAccessExcept , BoardIDs: []uint64{ 2 } } , 10 , Manage , Edit , Edit },
		{ "unknown mode fails closed" , &models.APIKey{ BoardAccess: "someday" , BoardIDs: []uint64{ 1 } } , 10 , None , None , None },
		{ "shared card, board allowed" , &models.APIKey{ BoardAccess: models.BoardAccessOnly , BoardIDs: []uint64{ 1 } } , 13 , None , None , Edit },
		{ "shared card, board blocked" , &models.APIKey{ BoardAccess: models.BoardAccessExcept , BoardIDs: []uint64{ 1 } } , 13 , None , None , None },
		{ "a limit adds nothing" , &models.APIKey{ BoardAccess: models.BoardAccessOnly , BoardIDs: []uint64{ 1 } } , 99 , None , None , None },
	}
	for _ , item := range rows {
		principal := &Principal{ UserID: item.user , Key: item.key }
		if got := Board( principal , board ); got != item.board {
			t.Errorf( "%s: board level %v, want %v" , item.name , got , item.board )
		}
		if got := List( principal , board , 7 ); got != item.list {
			t.Errorf( "%s: list level %v, want %v" , item.name , got , item.list )
		}
		if got := Card( principal , board , card ); got != item.card {
			t.Errorf( "%s: card level %v, want %v" , item.name , got , item.card )
		}
	}
}

func TestLevels( t *testing.T ) {
	board := &models.Board{ ID: 1 , OwnerID: 10 , Members: map[uint64]string{ 11: models.BoardRoleEditor , 12: models.BoardRoleViewer } ,
		Lists: []*models.List{ { ID: 7 } , { ID: 8 } } }
	card := &models.Card{ ID: 5 , BoardID: 1 , ListID: 7 , SharedWith: map[uint64]string{ 13: models.ModeEdit , 14: models.ModeView , 12: models.ModeEdit } }
	other_card := &models.Card{ ID: 6 , BoardID: 1 , ListID: 8 , SharedWith: map[uint64]string{} }
	past := time.Now().Add( -time.Hour )

	type row struct {
		name      string
		principal *Principal
		board     Level
		card      Level
		other     Level
	}
	rows := []row{
		{ "owner" , &Principal{ UserID: 10 } , Manage , Edit , Edit },
		{ "editor" , &Principal{ UserID: 11 } , Edit , Edit , Edit },
		{ "viewer, card shared for edit" , &Principal{ UserID: 12 } , View , Edit , View },
		{ "card-only editor" , &Principal{ UserID: 13 } , None , Edit , None },
		{ "card-only viewer" , &Principal{ UserID: 14 } , None , View , None },
		{ "stranger" , &Principal{ UserID: 99 } , None , None , None },
		{ "guest board view" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeView } } , View , View , View },
		{ "guest board edit" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit } } , Edit , Edit , Edit },
		{ "guest card edit" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , CardID: 5 , Mode: models.ModeEdit } } , None , Edit , None },
		{ "guest column view" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , ListID: 7 , Mode: models.ModeView } } , None , View , None },
		{ "guest column edit" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , ListID: 7 , Mode: models.ModeEdit } } , None , Edit , None },
		{ "guest board view, column 7 only" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeView , VisibleListIDs: []uint64{ 7 } } } , View , View , None },
		{ "guest board edit, column 7 only" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit , VisibleListIDs: []uint64{ 7 } } } , View , Edit , None },
		{ "guest board edit, column 8 only" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit , VisibleListIDs: []uint64{ 8 } } } , View , None , Edit },
		{ "guest other board" , &Principal{ Share: &models.ShareLink{ BoardID: 2 , Mode: models.ModeEdit } } , None , None , None },
		{ "guest revoked" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit , RevokedAt: &past } } , None , None , None },
		{ "guest expired" , &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit , ExpiresAt: &past } } , None , None , None },
		{ "nil" , nil , None , None , None },
	}
	for _ , item := range rows {
		if got := Board( item.principal , board ); got != item.board {
			t.Errorf( "%s: board level %v, want %v" , item.name , got , item.board )
		}
		if got := Card( item.principal , board , card ); got != item.card {
			t.Errorf( "%s: card level %v, want %v" , item.name , got , item.card )
		}
		if got := Card( item.principal , board , other_card ); got != item.other {
			t.Errorf( "%s: other card level %v, want %v" , item.name , got , item.other )
		}
	}

	// A card that claims to belong to another board never matches.
	foreign := &models.Card{ ID: 5 , BoardID: 2 }
	if Card( &Principal{ UserID: 10 } , board , foreign ) != None {
		t.Errorf( "a card from another board must not inherit this board's rights" )
	}
}

// A column link reaches its own column and nothing else; everyone else's
// column level is their board level, capped at Edit.
func TestListLevels( t *testing.T ) {
	board := &models.Board{ ID: 1 , OwnerID: 10 , Members: map[uint64]string{ 12: models.BoardRoleViewer } ,
		Lists: []*models.List{ { ID: 7 } , { ID: 8 } } }
	column_edit := &Principal{ Share: &models.ShareLink{ BoardID: 1 , ListID: 7 , Mode: models.ModeEdit } }
	column_view := &Principal{ Share: &models.ShareLink{ BoardID: 1 , ListID: 7 , Mode: models.ModeView } }
	card_link := &Principal{ Share: &models.ShareLink{ BoardID: 1 , CardID: 5 , Mode: models.ModeEdit } }

	checks := []struct {
		name      string
		principal *Principal
		list_id   uint64
		want      Level
	}{
		{ "owner, capped at edit" , &Principal{ UserID: 10 } , 7 , Edit },
		{ "viewer" , &Principal{ UserID: 12 } , 8 , View },
		{ "column edit, own column" , column_edit , 7 , Edit },
		{ "column edit, other column" , column_edit , 8 , None },
		{ "column view, own column" , column_view , 7 , View },
		{ "card link" , card_link , 7 , None },
		{ "missing column" , &Principal{ UserID: 10 } , 9 , None },
	}
	for _ , check := range checks {
		if got := List( check.principal , board , check.list_id ); got != check.want {
			t.Errorf( "%s: list level %v, want %v" , check.name , got , check.want )
		}
	}
	if ListOnly( column_edit , board ) != 7 || CardOnly( column_edit , board ) {
		t.Errorf( "a column link is list-only, not card-only" )
	}
	if ListOnly( card_link , board ) != 0 || CardOnly( card_link , board ) == false {
		t.Errorf( "a card link is card-only" )
	}
}

// A link showing some columns edits cards only in those, and sees the rest
// as hidden.
func TestVisibleColumns( t *testing.T ) {
	board := &models.Board{ ID: 1 , OwnerID: 10 , Lists: []*models.List{ { ID: 7 } , { ID: 8 } } }
	guest := &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit , VisibleListIDs: []uint64{ 7 } } }
	if List( guest , board , 7 ) != Edit || List( guest , board , 8 ) != None {
		t.Errorf( "column levels %v / %v, want edit / none" , List( guest , board , 7 ) , List( guest , board , 8 ) )
	}
	if HiddenList( guest , board , 7 ) || HiddenList( guest , board , 8 ) == false {
		t.Errorf( "column 8 should be hidden and 7 not" )
	}
	whole := &Principal{ Share: &models.ShareLink{ BoardID: 1 , Mode: models.ModeEdit } }
	if HiddenList( whole , board , 8 ) || HiddenList( &Principal{ UserID: 10 } , board , 8 ) {
		t.Errorf( "an unrestricted link or a member hides nothing" )
	}
}

func TestLinkUsable( t *testing.T ) {
	past := time.Now().Add( -time.Hour )
	closed := &models.Board{ ID: 1 }
	open := &models.Board{ ID: 1 , AllowQuickShare: true }
	cases := []struct {
		name  string
		link  *models.ShareLink
		board *models.Board
		want  bool
	}{
		{ "an owner's link, sharing off" , &models.ShareLink{ BoardID: 1 } , closed , true },
		{ "a quick link, sharing on" , &models.ShareLink{ BoardID: 1 , Quick: true } , open , true },
		{ "a quick link, sharing off" , &models.ShareLink{ BoardID: 1 , Quick: true } , closed , false },
		{ "another board's link" , &models.ShareLink{ BoardID: 2 } , open , false },
		{ "a revoked link" , &models.ShareLink{ BoardID: 1 , RevokedAt: &past } , open , false },
		{ "an expired link" , &models.ShareLink{ BoardID: 1 , ExpiresAt: &past } , open , false },
		{ "no link" , nil , open , false },
		{ "no board" , &models.ShareLink{ BoardID: 1 } , nil , false },
	}
	for _ , item := range cases {
		if got := LinkUsable( item.link , item.board ); got != item.want { t.Errorf( "%s: %v" , item.name , got ) }
	}
}

func TestQuickLinkGrantsOnlyItsCardWhileAllowed( t *testing.T ) {
	board := &models.Board{ ID: 1 , AllowQuickShare: true }
	card := &models.Card{ ID: 5 , BoardID: 1 }
	other := &models.Card{ ID: 6 , BoardID: 1 }
	guest := &Principal{ Share: &models.ShareLink{ BoardID: 1 , CardID: 5 , Quick: true , Mode: models.ModeView } }
	if Card( guest , board , card ) != View { t.Errorf( "its own card is not readable" ) }
	if Card( guest , board , other ) != None { t.Errorf( "another card is readable" ) }
	if Board( guest , board ) != None { t.Errorf( "the board is reachable" ) }
	board.AllowQuickShare = false
	if Card( guest , board , card ) != None { t.Errorf( "a paused link still reads its card" ) }
}

// A viewer (the viewer role, or a view link) sees what the account sees and
// changes nothing: every level stops at View, and they are never the owner.
func TestReadOnlyStopsAtView( t *testing.T ) {
	board := &models.Board{ ID: 1 , OwnerID: 10 , Members: map[uint64]string{ 11: models.BoardRoleEditor } ,
		Lists: []*models.List{ { ID: 5 , Title: "To do" } } }
	card := &models.Card{ ID: 7 , BoardID: 1 , ListID: 5 , SharedWith: map[uint64]string{ 12: "edit" } }
	for _ , user := range []uint64{ 10 , 11 } {
		principal := &Principal{ UserID: user , ReadOnly: true }
		if got := Board( principal , board ); got != View { t.Fatalf( "user %d board: %v" , user , got ) }
		if got := List( principal , board , 5 ); got != View { t.Fatalf( "user %d list: %v" , user , got ) }
		if got := Card( principal , board , card ); got != View { t.Fatalf( "user %d card: %v" , user , got ) }
		if Owner( principal , board ) { t.Fatalf( "user %d is the owner" , user ) }
	}
	if got := Card( &Principal{ UserID: 12 , ReadOnly: true } , board , card ); got != View { t.Fatalf( "a card shared for edit: %v" , got ) }
	if got := Board( &Principal{ UserID: 10 } , board ); got != Manage { t.Fatalf( "the owner, not read-only: %v" , got ) }
}
