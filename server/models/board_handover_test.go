package models

import "testing"

func TestTransferBoards( t *testing.T ) {
	store := testStore( t )
	from , _ := CreateUser( store , "From" , "user" )
	to , _ := CreateUser( store , "To" , "user" )
	other , _ := CreateUser( store , "Other" , "user" )
	shared , err := CreateBoard( store , from.ID , "Shared" , []string{ "A" } )
	if err != nil { t.Fatal( err ) }
	if _ , err = SetMember( store , shared.ID , to.ID , BoardRoleViewer ); err != nil { t.Fatal( err ) }
	trashed , _ := CreateBoard( store , from.ID , "Trashed" , []string{ "A" } )
	if err = TrashBoard( store , trashed.ID , from.ID ); err != nil { t.Fatal( err ) }
	theirs , _ := CreateBoard( store , other.ID , "Theirs" , []string{ "A" } )

	dry , err := TransferBoards( store , from.ID , to.ID , "" , true )
	if err != nil || len( dry ) != 2 { t.Fatalf( "dry run: %v %v" , dry , err ) }
	if board , _ := GetBoard( store , shared.ID ); board.OwnerID != from.ID { t.Fatal( "dry run wrote" ) }

	moved , err := TransferBoards( store , from.ID , to.ID , "" , false )
	if err != nil || len( moved ) != 2 { t.Fatalf( "%v %v" , moved , err ) }
	board , _ := GetBoard( store , shared.ID )
	if board.OwnerID != to.ID || board.RoleOf( from.ID ) != "" || board.Members[ to.ID ] != "" { t.Fatalf( "shared board: %+v" , board ) }
	if board , _ := GetBoard( store , theirs.ID ); board.OwnerID != other.ID { t.Fatal( "someone else's board moved" ) }

	list , _ , _ := ListBoardsForUser( store , to.ID )
	if len( list ) != 1 || list[ 0 ].Role != BoardRoleOwner { t.Fatalf( "to's home: %+v" , list ) }
	if list , _ , _ = ListBoardsForUser( store , from.ID ); len( list ) != 0 { t.Fatalf( "from still sees %+v" , list ) }

	// Back again, keeping the giver as an editor.
	if _ , err = TransferBoards( store , to.ID , from.ID , BoardRoleEditor , false ); err != nil { t.Fatal( err ) }
	board , _ = GetBoard( store , shared.ID )
	if board.OwnerID != from.ID || board.RoleOf( to.ID ) != BoardRoleEditor { t.Fatalf( "keep: %+v" , board ) }
	if _ , err = TransferBoards( store , from.ID , from.ID , "" , false ); err == nil { t.Fatal( "same user accepted" ) }
}
