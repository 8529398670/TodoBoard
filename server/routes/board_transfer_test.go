package routes

import (
	bytes "bytes"
	testing "testing"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	db "todoboard/server/db"
	models "todoboard/server/models"
)

// TodoBoard's own parts when an account moves to another instance
// (models/board_transfer.go, spec AUTH-87, AUTH-89): the boards it owns go
// along, solo ones leave the source and shared ones pass to an heir there;
// boards others own stay.

// boardWorld is Alice's boards in one instance, and the people on them.
type boardWorld struct {
	bob , carl , dana *models.User
	solo , team , bobs *models.Board
	// On Solo: first and second linked two way, third in the trash, and
	// first linked to a card on Bob's board too (that link stays behind).
	first , second , third *models.Card
	teamCard , bobsCard   *models.Card
	folder , empty        *models.Folder
}

var testPicture = &models.ProductImage{ ContentType: "image/png" , Data: []byte( "\x89PNG picture bytes" ) }

func newBoardWorld( t *testing.T , store *db.Store , alice *models.User ) ( world *boardWorld ) {
	t.Helper()
	must := func( err error ) {
		t.Helper()
		if err != nil { t.Fatal( err ) }
	}
	world = &boardWorld{}
	var err error
	world.bob , _ = models.CreateUser( store , "Bob" , models.RoleUser )
	world.carl , _ = models.CreateUser( store , "Carl" , models.RoleUser )
	world.dana , _ = models.CreateUser( store , "Dana" , models.RoleUser )
	lists := []string{ "To do" , "Doing" , "Done" }

	// Solo: Alice's alone.
	world.solo , err = models.CreateBoard( store , alice.ID , "Solo" , lists )
	must( err )
	todo := world.solo.SortedLists()[ 0 ].ID
	world.first , err = models.CreateCard( store , world.solo.ID , todo , "First" , nil , alice.ID , "Alice" )
	must( err )
	assignees := []uint64{ alice.ID }
	_ , _ , err = models.PatchCard( store , world.solo.ID , world.first.ID , &models.CardPatch{ Assignees: &assignees } , "Alice" )
	must( err )
	_ , err = models.SetCardImage( store , world.solo.ID , world.first.ID , testPicture )
	must( err )
	_ , err = models.SetCardProduct( store , world.solo.ID , world.first.ID , "" , &models.Product{ Status: models.ProductOK , Title: "Kettle" } , &models.ProductImage{ ContentType: "image/jpeg" , Data: []byte( "kettle" ) } )
	must( err )
	_ , err = models.AddComment( store , world.solo.ID , world.first.ID , alice.ID , "Alice" , "Mine" )
	must( err )
	world.second , err = models.CopyCard( store , world.solo.ID , world.first.ID , models.TransferPlace{ BoardID: world.solo.ID , ListID: todo } , models.MirrorTwoWay , alice.ID , "Alice" )
	must( err )
	world.third , err = models.CreateCard( store , world.solo.ID , todo , "Third" , nil , alice.ID , "Alice" )
	must( err )
	must( models.TrashCard( store , world.solo.ID , world.third.ID , "Alice" ) )

	// Team: Alice's, with Bob viewing and Carl editing. Carl is the heir.
	world.team , err = models.CreateBoard( store , alice.ID , "Team" , lists )
	must( err )
	_ , err = models.SetMember( store , world.team.ID , world.bob.ID , models.BoardRoleViewer )
	must( err )
	_ , err = models.SetMember( store , world.team.ID , world.carl.ID , models.BoardRoleEditor )
	must( err )
	must( models.SetBoardFolder( store , world.carl.ID , world.team.ID , mustFolder( t , store , world.carl.ID , "Carl's" ).ID ) )
	world.teamCard , err = models.CreateCard( store , world.team.ID , world.team.SortedLists()[ 0 ].ID , "Plan" , nil , world.carl.ID , "Carl" )
	must( err )
	_ , err = models.AddComment( store , world.team.ID , world.teamCard.ID , world.carl.ID , "Carl" , "Carl's comment" )
	must( err )

	// Bob's: Bob owns it, Alice edits.
	world.bobs , err = models.CreateBoard( store , world.bob.ID , "Bob's" , lists )
	must( err )
	_ , err = models.SetMember( store , world.bobs.ID , alice.ID , models.BoardRoleEditor )
	must( err )
	world.bobsCard , err = models.CopyCard( store , world.solo.ID , world.first.ID , models.TransferPlace{ BoardID: world.bobs.ID , ListID: world.bobs.SortedLists()[ 0 ].ID } , models.MirrorOneWay , alice.ID , "Alice" )
	must( err )

	// Alice's folders: Solo, Team and Bob's filed in Work; Empty has none.
	world.folder = mustFolder( t , store , alice.ID , "Work" )
	world.empty , err = models.CreateFolderIn( store , alice.ID , "Empty" , world.folder.ID )
	must( err )
	for _ , board := range []*models.Board{ world.solo , world.team , world.bobs } {
		must( models.SetBoardFolder( store , alice.ID , board.ID , world.folder.ID ) )
	}

	// Notifications: Solo, its first card, and Bob's board (which stays).
	must( models.SetBoardSubscription( store , alice.ID , world.solo.ID , &models.EventSet{ Due: true , Changes: true } ) )
	must( models.SetCardSubscription( store , alice.ID , world.solo.ID , world.first.ID , &models.EventSet{ Assigned: true } ) )
	must( models.SetBoardSubscription( store , alice.ID , world.bobs.ID , &models.EventSet{ Due: true } ) )
	_ , err = models.SetCardAlerts( store , alice.ID , world.solo.ID , world.first.ID , []time.Time{ time.Now().Add( time.Hour ) } , time.Now() )
	must( err )

	prefs := models.DefaultUserPrefs()
	prefs.Timezone , prefs.PushoverUserKey , prefs.NumberCards = "Europe/London" , "abcdefghijklmnopqrstuvwxyz0123" , true
	must( models.SaveUserPrefs( store , alice.ID , prefs ) )
	return
}

func mustFolder( t *testing.T , store *db.Store , user_id uint64 , name string ) ( folder *models.Folder ) {
	t.Helper()
	folder , err := models.CreateFolder( store , user_id , name )
	if err != nil { t.Fatal( err ) }
	return
}

// boardsByTitle is the boards user is on, by title.
func boardsByTitle( t *testing.T , store *db.Store , user_id uint64 ) ( boards map[ string ]*models.BoardSummary ) {
	t.Helper()
	list , _ , err := models.ListBoardsForUser( store , user_id )
	if err != nil { t.Fatal( err ) }
	boards = map[ string ]*models.BoardSummary{}
	for _ , board := range list { boards[ board.Title ] = board }
	return
}

func cardsByTitle( t *testing.T , store *db.Store , board_id uint64 ) ( cards map[ string ]*models.Card ) {
	t.Helper()
	list , err := models.ListCards( store , board_id )
	if err != nil { t.Fatal( err ) }
	cards = map[ string ]*models.Card{}
	for _ , card := range list { cards[ card.Title ] = card }
	return
}

// checkArrived checks Alice's boards in the target: what moved, complete,
// with its ids pointing at each other, and nothing of Bob's.
func checkArrived( t *testing.T , source *db.Store , target *db.Store , moved_id uint64 , world *boardWorld ) {
	t.Helper()
	boards := boardsByTitle( t , target , moved_id )
	if len( boards ) != 2 || boards[ "Solo" ] == nil || boards[ "Team" ] == nil { t.Fatalf( "boards in the target: %v" , boards ) }
	solo , err := models.GetBoard( target , boards[ "Solo" ].ID )
	if err != nil { t.Fatal( err ) }
	if solo.OwnerID != moved_id || len( solo.Members ) != 0 || len( solo.Lists ) != 3 { t.Fatalf( "solo %+v" , solo ) }
	// The slug works, and does not take one the target had.
	if models.BoardIDForSlug( target , solo.Slug ) != solo.ID { t.Fatalf( "slug %q does not find the board" , solo.Slug ) }
	// The linked copy shares First's title, so they are told apart by UID.
	cards , err := models.ListCards( target , solo.ID )
	if err != nil { t.Fatal( err ) }
	var first , second *models.Card
	for _ , card := range cards {
		if card.UID == world.first.UID { first = card }
		if card.UID == world.second.UID { second = card }
	}
	if len( cards ) != 2 || first == nil || second == nil { t.Fatalf( "cards %+v" , cards ) }
	if first.UID != world.first.UID || len( first.Assignees ) != 1 || first.Assignees[ 0 ] != moved_id || first.Product == nil { t.Fatalf( "first %+v" , first ) }
	// The link between them came along, and both know it; the one to Bob's
	// board did not.
	links , err := models.ListCardLinks( target , solo.ID , first.ID )
	if err != nil { t.Fatal( err ) }
	if len( links ) != 1 || links[ 0 ].CardID != second.ID || links[ 0 ].BoardID != solo.ID || first.Mirror != models.MirrorLinked || second.Mirror != models.MirrorLinked { t.Fatalf( "links %+v, first %q, second %q" , links , first.Mirror , second.Mirror ) }
	// The picture and the photo open under the target's keys.
	image , err := models.GetCardImage( target , solo.ID , first.ID )
	if err != nil || bytes.Equal( image.Data , testPicture.Data ) == false { t.Fatalf( "image %v %v" , image , err ) }
	if photo , err := models.GetProductImage( target , solo.ID , first.ID ); err != nil || string( photo.Data ) != "kettle" { t.Fatalf( "photo %v %v" , photo , err ) }
	comments , err := models.ListComments( target , solo.ID , first.ID )
	if err != nil { t.Fatal( err ) }
	if len( comments ) != 1 || comments[ 0 ].Text != "Mine" || comments[ 0 ].AuthorID != moved_id || comments[ 0 ].CardID != first.ID { t.Fatalf( "comments %+v" , comments ) }
	trash , err := models.ListTrash( target , solo.ID )
	if err != nil { t.Fatal( err ) }
	if len( trash ) != 1 || trash[ 0 ].Title != "Third" || trash[ 0 ].BoardID != solo.ID { t.Fatalf( "trash %+v" , trash ) }
	if restored , err := models.RestoreCard( target , solo.ID , trash[ 0 ].ID , "Alice" ); err != nil || restored.Title != "Third" { t.Fatalf( "restore %v %v" , restored , err ) }

	// Team came as a copy of Alice's own, with nobody else on it.
	team , err := models.GetBoard( target , boards[ "Team" ].ID )
	if err != nil { t.Fatal( err ) }
	if team.OwnerID != moved_id || len( team.Members ) != 0 { t.Fatalf( "team %+v" , team ) }
	team_cards := cardsByTitle( t , target , team.ID )
	if plan := team_cards[ "Plan" ]; plan == nil || plan.CreatedBy != 0 { t.Fatalf( "team cards %v" , team_cards ) }
	if comments , _ := models.ListComments( target , team.ID , team_cards[ "Plan" ].ID ); len( comments ) != 1 || comments[ 0 ].AuthorID != 0 || comments[ 0 ].By != "Carl" { t.Fatalf( "Carl's comment %+v" , comments ) }

	// Folders: Work holds the two boards that moved, Empty sits inside it.
	folders , err := models.ListFolders( target , moved_id )
	if err != nil { t.Fatal( err ) }
	named := map[ string ]*models.Folder{}
	for _ , folder := range folders { named[ folder.Name ] = folder }
	if len( folders ) != 2 || named[ "Work" ] == nil || named[ "Empty" ] == nil || named[ "Empty" ].Parent != named[ "Work" ].ID { t.Fatalf( "folders %+v" , folders ) }
	if boards[ "Solo" ].Folder != named[ "Work" ].ID || boards[ "Team" ].Folder != named[ "Work" ].ID { t.Fatalf( "filed %+v %+v" , boards[ "Solo" ] , boards[ "Team" ] ) }

	// Notifications on the new ids; Bob's board's stayed behind.
	if got := models.GetBoardSubscription( target , moved_id , solo.ID ); got == nil || got.Due == false || got.Changes == false { t.Fatalf( "board subscription %+v" , got ) }
	if got := models.GetCardSubscription( target , moved_id , solo.ID , first.ID ); got == nil || got.Assigned == false { t.Fatalf( "card subscription %+v" , got ) }
	if got := models.CardAlerts( target , moved_id , solo.ID , first.ID ); len( got ) != 1 { t.Fatalf( "card alerts %v" , got ) }

	prefs , err := models.GetUserPrefs( target , moved_id )
	if err != nil { t.Fatal( err ) }
	if prefs.Timezone != "Europe/London" || prefs.NumberCards == false || prefs.PushoverUserKey != "" { t.Fatalf( "prefs %+v" , prefs ) }
}

// checkLeft checks the source once Alice was deleted as moved.
func checkLeft( t *testing.T , source *db.Store , world *boardWorld ) {
	t.Helper()
	if _ , err := models.GetBoard( source , world.solo.ID ); err == nil { t.Fatal( "the solo board is still at the source" ) }
	if models.BoardIDForSlug( source , world.solo.Slug ) != 0 { t.Fatal( "the solo board's slug is still held" ) }
	if _ , err := models.GetCardImage( source , world.solo.ID , world.first.ID ); err == nil { t.Fatal( "the solo board's picture is still there" ) }
	// The link to Bob's board ended with it; Bob's card stays.
	if bobs_card , err := models.GetCard( source , world.bobs.ID , world.bobsCard.ID ); err != nil || bobs_card.Mirror != models.MirrorNone { t.Fatalf( "Bob's card %+v %v" , bobs_card , err ) }

	team , err := models.GetBoard( source , world.team.ID )
	if err != nil { t.Fatal( err ) }
	if team.OwnerID != world.carl.ID || len( team.Members ) != 1 || team.Members[ world.bob.ID ] != models.BoardRoleViewer { t.Fatalf( "team at the source %+v" , team ) }
	carl := boardsByTitle( t , source , world.carl.ID )[ "Team" ]
	if carl == nil || carl.Role != models.BoardRoleOwner || carl.Folder == 0 { t.Fatalf( "Carl's row %+v" , carl ) }
	if bob := boardsByTitle( t , source , world.bob.ID )[ "Team" ]; bob == nil || bob.Role != models.BoardRoleViewer { t.Fatalf( "Bob's row %+v" , bob ) }
	if cards := cardsByTitle( t , source , team.ID ); cards[ "Plan" ] == nil { t.Fatalf( "team cards %v" , cards ) }

	bobs , err := models.GetBoard( source , world.bobs.ID )
	if err != nil { t.Fatal( err ) }
	if bobs.OwnerID != world.bob.ID || len( bobs.Members ) != 0 { t.Fatalf( "Bob's board %+v" , bobs ) }
}

func TestAMoveTakesTheBoardsTheAccountOwns( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner , _ := controlOwner( t , fixture )
	to , target , _ := secondInstance( t , fixture )
	world := newBoardWorld( t , fixture.store , fixture.alice )
	// The target already has a board on Solo's slug, and ids of its own.
	other , _ := models.CreateUser( target , "Other" , models.RoleUser )
	taken , err := models.CreateBoard( target , other.ID , "Solo" , []string{ "A" } )
	if err != nil { t.Fatal( err ) }

	status , reply := send( t , owner , movePath( fixture.store.Scope() , fixture.alice.ID ) , fiber.Map{ "to_iid": to.IID } )
	if status != fiber.StatusOK || reply[ "source_deleted" ] != true { t.Fatalf( "%d %v" , status , reply ) }
	if got := part( t , reply , "boards" ); got[ "imported" ] != float64( 2 ) { t.Fatalf( "%v" , reply ) }
	if got := part( t , reply , "board_notifications" ); got[ "imported" ] != float64( 3 ) { t.Fatalf( "%v" , reply ) }
	if got := part( t , reply , "folders" ); got[ "imported" ] != float64( 2 ) { t.Fatalf( "%v" , reply ) }
	if got := part( t , reply , "preferences" ); got[ "imported" ] != float64( 1 ) { t.Fatalf( "%v" , reply ) }
	behind := notTransferred( t , reply[ "not_transferred" ] )
	if len( behind ) != 1 || behind[ "shared_cards" ] == "" { t.Fatalf( "not_transferred %v" , behind ) }
	moved_id := uint64( reply[ "user_id" ].( float64 ) )
	checkArrived( t , fixture.store , target , moved_id , world )
	if solo := boardsByTitle( t , target , moved_id )[ "Solo" ]; solo.Slug == taken.Slug { t.Fatalf( "the slug %q clashes" , solo.Slug ) }
	if models.BoardIDForSlug( target , taken.Slug ) != taken.ID { t.Fatal( "the target's own board lost its slug" ) }
	checkLeft( t , fixture.store , world )
}

func TestADryRunMoveChangesNoBoards( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner , _ := controlOwner( t , fixture )
	to , target , _ := secondInstance( t , fixture )
	world := newBoardWorld( t , fixture.store , fixture.alice )
	into , _ := models.CreateUser( target , "Ali" , models.RoleUser )
	count := func( store *db.Store ) ( boards int ) {
		store.ForEach( db.BucketBoards , func() any { return &models.Board{} } , func( []byte , any ) bool { boards++; return true } )
		return
	}
	source_boards , target_boards := count( fixture.store ) , count( target )
	for _ , body := range []fiber.Map{ { "to_iid": to.IID , "dry_run": true } , { "to_iid": to.IID , "dry_run": true , "into_user_id": into.ID } } {
		status , reply := send( t , owner , movePath( fixture.store.Scope() , fixture.alice.ID ) , body )
		if status != fiber.StatusOK || reply[ "dry_run" ] != true || part( t , reply , "boards" )[ "imported" ] != float64( 2 ) { t.Fatalf( "%d %v" , status , reply ) }
	}
	if count( fixture.store ) != source_boards || count( target ) != target_boards { t.Fatal( "a dry run changed the boards" ) }
	if len( boardsByTitle( t , target , into.ID ) ) != 0 { t.Fatal( "a dry run filed boards" ) }
	if folders , _ := models.ListFolders( target , into.ID ); len( folders ) != 0 { t.Fatal( "a dry run made folders" ) }
	if team , _ := models.GetBoard( fixture.store , world.team.ID ); team.OwnerID != fixture.alice.ID || len( team.Members ) != 2 { t.Fatalf( "a dry run changed Team %+v" , team ) }
	if len( boardsByTitle( t , fixture.store , fixture.alice.ID ) ) != 3 { t.Fatal( "a dry run changed the source" ) }
}

// An export into an import (the relay between two containers) gives what
// the move gives.
func TestABundleRelayMovesBoardsAsTheMoveDoes( t *testing.T ) {
	fixture := newAuthFixture( t )
	_ , target , _ := secondInstance( t , fixture )
	world := newBoardWorld( t , fixture.store , fixture.alice )
	arrival , _ := models.CreateUser( target , "Alice" , models.RoleUser )
	status , bundle , reply := exportBundle( t , fixture.app , fixture.signIn( t , fixture.owner.ID ) , "" , fixture.alice.ID )
	if status != fiber.StatusOK { t.Fatalf( "%d %v" , status , reply ) }
	_ , contents := unpackBundle( t , bundle )
	if bytes.Contains( contents[ "parts/preferences.jsonl" ] , []byte( "abcdefghijklmnopqrstuvwxyz0123" ) ) { t.Fatal( "the Pushover key is in the bundle" ) }
	if bytes.Contains( contents[ "parts/boards.jsonl" ] , []byte( `"shared_with":{"` ) ) { t.Fatal( "card shares are in the bundle" ) }
	target_owner , _ := models.OwnerID( target )
	status , reply = importBundle( t , fixture.app , signInTo( t , fixture , target , target_owner ) , "" , arrival.ID , "" , bundle )
	if status != fiber.StatusOK || part( t , reply , "boards" )[ "imported" ] != float64( 2 ) { t.Fatalf( "%d %v" , status , reply ) }
	checkArrived( t , fixture.store , target , arrival.ID , world )
	// The import deletes nothing; the relay's delete with moved does.
	if len( boardsByTitle( t , fixture.store , fixture.alice.ID ) ) != 3 { t.Fatal( "the import changed the source" ) }
	if status , reply = send( t , fixture.signIn( t , fixture.owner.ID ) , "/api/admin/users/" + idText( fixture.alice.ID ) + "/delete" , fiber.Map{ "moved": true } ); status != fiber.StatusOK { t.Fatalf( "%d %v" , status , reply ) }
	checkLeft( t , fixture.store , world )
}

// Without moved, a delete is as it was: every board the account owned
// passes to whoever deleted it, shared or not.
func TestAPlainDeletePassesBoardsToTheDeleter( t *testing.T ) {
	fixture := newAuthFixture( t )
	world := newBoardWorld( t , fixture.store , fixture.alice )
	if status , reply := send( t , fixture.signIn( t , fixture.owner.ID ) , "/api/admin/users/" + idText( fixture.alice.ID ) + "/delete" , fiber.Map{} ); status != fiber.StatusOK { t.Fatalf( "%d %v" , status , reply ) }
	for _ , id := range []uint64{ world.solo.ID , world.team.ID } {
		board , err := models.GetBoard( fixture.store , id )
		if err != nil || board.OwnerID != fixture.owner.ID { t.Fatalf( "board %d: %+v %v" , id , board , err ) }
	}
	if cards , _ := models.ListCards( fixture.store , world.solo.ID ); len( cards ) != 2 { t.Fatalf( "solo cards %v" , cards ) }
	if team , _ := models.GetBoard( fixture.store , world.team.ID ); len( team.Members ) != 2 { t.Fatalf( "team members %v" , team.Members ) }
	if bobs , _ := models.GetBoard( fixture.store , world.bobs.ID ); bobs.OwnerID != world.bob.ID || len( bobs.Members ) != 0 { t.Fatalf( "Bob's board %+v" , bobs ) }
}

// Copying from an account still copies none of these: they are listed
// under not_copied with their reasons, and nothing is made.
func TestCopyFromStillLeavesBoardsBehind( t *testing.T ) {
	fixture := newAuthFixture( t )
	newBoardWorld( t , fixture.store , fixture.alice )
	erin , _ := models.CreateUser( fixture.store , "Erin" , models.RoleUser )
	status , reply := send( t , fixture.signIn( t , fixture.owner.ID ) , copyPath( erin.ID ) , fiber.Map{ "from_user_id": fixture.alice.ID } )
	if status != fiber.StatusOK { t.Fatalf( "%d %v" , status , reply ) }
	not_copied := map[ string ]string{}
	for _ , each := range reply[ "not_copied" ].( []any ) {
		row := each.( map[ string ]any )
		not_copied[ row[ "name" ].( string ) ] = row[ "reason" ].( string )
	}
	for _ , name := range []string{ "boards" , "shared_cards" , "board_notifications" , "folders" } {
		if not_copied[ name ] == "" { t.Errorf( "%s is not under not_copied: %v" , name , not_copied ) }
	}
	if not_copied[ "boards" ] != "shared with the board's members, with their cards, comments and pictures: add the person to the board instead" { t.Errorf( "boards' reason changed: %q" , not_copied[ "boards" ] ) }
	if got := boardsByTitle( t , fixture.store , erin.ID ); len( got ) != 0 { t.Fatalf( "the copy made boards %v" , got ) }
	if folders , _ := models.ListFolders( fixture.store , erin.ID ); len( folders ) != 0 { t.Fatal( "the copy made folders" ) }
}

// A board in the owner's trash moves into the trash in the target, its
// card links with it.
func TestATrashedBoardMovesInTheTrash( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner , _ := controlOwner( t , fixture )
	to , target , _ := secondInstance( t , fixture )
	old , err := models.CreateBoard( fixture.store , fixture.alice.ID , "Old" , []string{ "To do" , "Doing" , "Done" } )
	if err != nil { t.Fatal( err ) }
	list := old.SortedLists()[ 0 ].ID
	card , err := models.CreateCard( fixture.store , old.ID , list , "Kept" , nil , fixture.alice.ID , "Alice" )
	if err != nil { t.Fatal( err ) }
	if _ , err = models.CopyCard( fixture.store , old.ID , card.ID , models.TransferPlace{ BoardID: old.ID , ListID: list } , models.MirrorOneWay , fixture.alice.ID , "Alice" ); err != nil { t.Fatal( err ) }
	if err = models.TrashBoard( fixture.store , old.ID , fixture.alice.ID ); err != nil { t.Fatal( err ) }

	status , reply := send( t , owner , movePath( fixture.store.Scope() , fixture.alice.ID ) , fiber.Map{ "to_iid": to.IID } )
	if status != fiber.StatusOK || part( t , reply , "boards" )[ "imported" ] != float64( 1 ) { t.Fatalf( "%d %v" , status , reply ) }
	moved_id := uint64( reply[ "user_id" ].( float64 ) )
	trashed , err := models.ListTrashedBoards( target , moved_id )
	if err != nil || len( trashed ) != 1 { t.Fatalf( "trashed %v %v" , trashed , err ) }
	restored , err := models.RestoreBoard( target , moved_id , trashed[ 0 ].ID )
	if err != nil { t.Fatal( err ) }
	cards , _ := models.ListCards( target , restored.ID )
	mirrors := map[ string ]int{}
	for _ , each := range cards { mirrors[ each.Mirror ]++ }
	if len( cards ) != 2 || mirrors[ models.MirrorLinked ] != 1 || mirrors[ models.MirrorCopy ] != 1 { t.Fatalf( "cards %v" , mirrors ) }
	if _ , err = models.GetBoard( fixture.store , old.ID ); err == nil { t.Fatal( "the trashed board is still at the source" ) }
}
