package models

import (
	errors "errors"
	testing "testing"
	time "time"

	db "todoboard/server/db"
)

func alertCard( t *testing.T , store *db.Store ) ( owner *User , board *Board , card *Card ) {
	t.Helper()
	owner , _ = CreateUser( store , "Owner" , RoleAdmin )
	board , _ = CreateBoard( store , owner.ID , "Lab" , []string{ "To do" } )
	card , err := CreateCard( store , board.ID , board.Lists[ 0 ].ID , "Report" , nil , owner.ID , "Owner" )
	if err != nil { t.Fatal( err ) }
	return
}

func TestCardAlertsAreSetAndTakenOnce( t *testing.T ) {
	store := testStore( t )
	owner , board , card := alertCard( t , store )
	now := time.Date( 2026 , 11 , 2 , 12 , 0 , 0 , 0 , time.UTC )
	soon , later := now.Add( time.Hour ) , now.Add( 48 * time.Hour )

	alerts , err := SetCardAlerts( store , owner.ID , board.ID , card.ID , []time.Time{ later , soon , soon } , now )
	if err != nil || len( alerts ) != 2 || alerts[ 0 ].Equal( soon ) == false { t.Fatalf( "expected both, soonest first: %v %v" , alerts , err ) }
	if GetCardSubscription( store , owner.ID , board.ID , card.ID ) != nil { t.Error( "an alert is not a subscription override" ) }

	if _ , err = SetCardAlerts( store , owner.ID , board.ID , card.ID , []time.Time{ now } , now ); errors.Is( err , ErrAlertPast ) == false { t.Errorf( "past: %v" , err ) }
	many := []time.Time{}
	for count := 1; count <= MaxCardAlerts + 1; count += 1 { many = append( many , now.Add( time.Duration( count ) * time.Hour ) ) }
	if _ , err = SetCardAlerts( store , owner.ID , board.ID , card.ID , many , now ); errors.Is( err , ErrTooManyAlerts ) == false { t.Errorf( "too many: %v" , err ) }
	if got := CardAlerts( store , owner.ID , board.ID , card.ID ); len( got ) != 2 { t.Fatalf( "a refused save changed the list: %v" , got ) }

	if due , _ := TakeDueAlerts( store , soon.Add( -time.Second ) ); len( due ) != 0 { t.Errorf( "early: %v" , due ) }
	if due , _ := TakeDueAlerts( store , soon ); len( due ) != 1 || due[ 0 ].CardID != card.ID || due[ 0 ].UserID != owner.ID { t.Errorf( "on time: %v" , due ) }
	if due , _ := TakeDueAlerts( store , soon ); len( due ) != 0 { t.Errorf( "taken twice: %v" , due ) }
	if got := CardAlerts( store , owner.ID , board.ID , card.ID ); len( got ) != 1 || got[ 0 ].Equal( later ) == false { t.Errorf( "left: %v" , got ) }
}

func TestCardAlertsFollowTheCard( t *testing.T ) {
	store := testStore( t )
	owner , board , card := alertCard( t , store )
	bob , _ := CreateUser( store , "Bob" , RoleUser )
	SetMember( store , board.ID , bob.ID , BoardRoleEditor )
	other , _ := CreateBoard( store , owner.ID , "Home" , []string{ "To do" } )
	now := time.Now()
	at := []time.Time{ now.Add( time.Hour ) }
	for _ , user := range []*User{ owner , bob } {
		if _ , err := SetCardAlerts( store , user.ID , board.ID , card.ID , at , now ); err != nil { t.Fatal( err ) }
	}

	if err := TrashCard( store , board.ID , card.ID , "Owner" ); err != nil { t.Fatal( err ) }
	if _ , err := RestoreCard( store , board.ID , card.ID , "Owner" ); err != nil { t.Fatal( err ) }
	if got := CardAlerts( store , owner.ID , board.ID , card.ID ); len( got ) != 1 { t.Errorf( "a restored card lost its alert" ) }

	if _ , err := SendCard( store , board.ID , card.ID , TransferPlace{ BoardID: other.ID , ListID: other.Lists[ 0 ].ID } , "Owner" ); err != nil { t.Fatal( err ) }
	if got := CardAlerts( store , owner.ID , other.ID , card.ID ); len( got ) != 1 { t.Errorf( "a sent card lost its alert" ) }
	if got := CardAlerts( store , bob.ID , other.ID , card.ID ); len( got ) != 0 { t.Errorf( "bob is not on the new board: %v" , got ) }
	if got := CardAlerts( store , bob.ID , board.ID , card.ID ); len( got ) != 0 { t.Errorf( "left behind: %v" , got ) }
}
