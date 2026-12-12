package routes

import (
	testing "testing"

	fiber "github.com/gofiber/fiber/v3"

	models "todoboard/server/models"
)

// TodoBoard's own parts of a copy: preferences are copied (without where the
// notifications go), boards and what hangs off them are not.

func TestCopyingTakesPreferencesButNotPushover( t *testing.T ) {
	fixture := newAuthFixture( t )
	bob , _ := models.CreateUser( fixture.store , "Bob" , models.RoleUser )
	theirs := models.DefaultUserPrefs()
	theirs.Timezone = "Europe/Paris"
	theirs.NumberCards = true
	theirs.PushoverUserKey = "abcdefghijklmnopqrstuvwxyz0123"
	theirs.PushoverDevice = "phone"
	if err := models.SaveUserPrefs( fixture.store , fixture.alice.ID , theirs ); err != nil { t.Fatal( err ) }
	owner := fixture.signIn( t , fixture.owner.ID )

	// A dry run counts it and writes nothing.
	status , reply := send( t , owner , copyPath( bob.ID ) , fiber.Map{ "from_user_id": fixture.alice.ID , "dry_run": true } )
	if status != fiber.StatusOK || part( t , reply , "preferences" )[ "copied" ] != float64( 1 ) { t.Fatalf( "dry run: %d %v" , status , reply ) }
	if got , _ := models.GetUserPrefs( fixture.store , bob.ID ); got.Timezone != "UTC" { t.Fatalf( "a dry run wrote %+v" , got ) }

	status , reply = send( t , owner , copyPath( bob.ID ) , fiber.Map{ "from_user_id": fixture.alice.ID } )
	if status != fiber.StatusOK || part( t , reply , "preferences" )[ "copied" ] != float64( 1 ) { t.Fatalf( "%d %v" , status , reply ) }
	got , _ := models.GetUserPrefs( fixture.store , bob.ID )
	if got.Timezone != "Europe/Paris" || got.NumberCards == false { t.Fatalf( "not copied: %+v" , got ) }
	if got.PushoverUserKey != "" || got.PushoverDevice != "" { t.Fatalf( "Pushover went with the copy: %+v" , got ) }

	// Bob has preferences of his own now: a second copy leaves them alone.
	status , reply = send( t , owner , copyPath( bob.ID ) , fiber.Map{ "from_user_id": fixture.alice.ID } )
	if status != fiber.StatusOK || part( t , reply , "preferences" )[ "skipped" ] != float64( 1 ) { t.Fatalf( "%d %v" , status , reply ) }

	not_copied := map[ string ]bool{}
	for _ , each := range reply[ "not_copied" ].( []any ) { not_copied[ each.( map[ string ]any )[ "name" ].( string ) ] = true }
	for _ , name := range []string{ "boards" , "shared_cards" , "board_notifications" , "folders" } {
		if not_copied[ name ] == false { t.Fatalf( "%s not listed as not copied: %v" , name , reply[ "not_copied" ] ) }
	}
}

func TestCopyingLeavesBoardsWhereTheyAre( t *testing.T ) {
	fixture := newAuthFixture( t )
	bob , _ := models.CreateUser( fixture.store , "Bob" , models.RoleUser )
	if _ , err := models.CreateBoard( fixture.store , fixture.alice.ID , "Groceries" , []string{ "To do" } ); err != nil { t.Fatal( err ) }
	owner := fixture.signIn( t , fixture.owner.ID )
	if status , reply := send( t , owner , copyPath( bob.ID ) , fiber.Map{ "from_user_id": fixture.alice.ID } ); status != fiber.StatusOK { t.Fatalf( "%d %v" , status , reply ) }
	boards , cards , err := models.ListBoardsForUser( fixture.store , bob.ID )
	if err != nil { t.Fatal( err ) }
	if len( boards ) != 0 || len( cards ) != 0 { t.Fatalf( "a copy gave Bob boards %+v, cards %+v" , boards , cards ) }
}
