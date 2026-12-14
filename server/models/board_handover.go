package models

import (
	"errors"

	"todoboard/server/db"
	"todoboard/server/encryption"
)

// HandedBoard is one board TransferBoards moved, as the operator sees it.
type HandedBoard struct {
	ID      uint64 `json:"id"`
	Title   string `json:"title"`
	Trashed bool   `json:"trashed"`
	Members int    `json:"members"`
}

// TransferBoards gives every board from_id owns, trashed ones too, to to_id
// inside one instance. to_id keeps its own row for a board it was already
// on (folder, icons); otherwise it gets a fresh one. keep_role says what
// from_id becomes on each board: "editor" or "viewer" keeps it as a member,
// "" takes it off the board the way removing a member does. With dry_run
// nothing is written and the list says what would move.
func TransferBoards( store *db.Store , from_id uint64 , to_id uint64 , keep_role string , dry_run bool ) ( moved []HandedBoard , err error ) {
	moved = []HandedBoard{}
	if from_id == 0 || to_id == 0 || from_id == to_id || ( keep_role != "" && ValidMemberRole( keep_role ) == false ) {
		err = ErrBadInput
		return
	}
	work := func( tx *db.Tx ) ( tx_err error ) {
		for _ , id := range []uint64{ from_id , to_id } {
			if tx_err = tx.Get( db.BucketUsers , encryption.Uint64ToBytes( id ) , &User{} ); tx_err != nil { return }
		}
		boards , tx_err := ownedBoardsTx( tx , from_id )
		if tx_err != nil { return }
		for _ , board := range boards {
			delete( board.Members , to_id )
			board.OwnerID = to_id
			if keep_role != "" {
				board.Members[ from_id ] = keep_role
			}
			moved = append( moved , HandedBoard{ ID: board.ID , Title: board.Title , Trashed: board.Trashed() , Members: len( board.Members ) } )
			if dry_run { continue }

			ref := &BoardRef{}
			if get_err := tx.Get( db.BucketUserBoards , db.Key( to_id , board.ID ) , ref ); get_err != nil && errors.Is( get_err , db.ErrNotFound ) == false {
				tx_err = get_err
				return
			}
			ref.Role = BoardRoleOwner
			if tx_err = tx.Put( db.BucketUserBoards , db.Key( to_id , board.ID ) , ref ); tx_err != nil { return }

			if keep_role != "" {
				old := &BoardRef{}
				tx.Get( db.BucketUserBoards , db.Key( from_id , board.ID ) , old )
				old.Role = keep_role
				if tx_err = tx.Put( db.BucketUserBoards , db.Key( from_id , board.ID ) , old ); tx_err != nil { return }
			} else {
				if tx_err = tx.Delete( db.BucketUserBoards , db.Key( from_id , board.ID ) ); tx_err != nil { return }
				if tx_err = deleteSubscriptionTx( tx , from_id , subscriptionBoard , board.ID , 0 ); tx_err != nil { return }
				if tx_err = unassignTx( tx , board.ID , from_id ); tx_err != nil { return }
			}
			if tx_err = putBoardTx( tx , board ); tx_err != nil { return }
		}
		return
	}
	if dry_run {
		err = store.Read( work )
	} else {
		err = store.Write( work )
	}
	if err != nil { moved = nil }
	return
}
