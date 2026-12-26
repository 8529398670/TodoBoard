package models

import (
	errors "errors"
	sort "sort"
	time "time"

	db "todoboard/server/db"
)

// Alerts: exact moments one person asked to be told about one card. They are
// that person's alone, need no due date, and come on top of the due-date
// reminders. Whether someone hears about due dates does not affect them.
//
// They sit in BucketSubscriptions under a kind of their own, so they leave
// with a board or an account and travel with a move like the rest of a
// person's notification settings. The scheduler (server/notify) takes a time
// off the list as it handles it, so a list only holds what is still to come.
// That is also what clears the alerts of a deleted card, and why trashing one
// leaves them: restored in time, it still alerts.

const MaxCardAlerts = 10

var (
	ErrAlertPast     = errors.New( "alert time is in the past" )
	ErrTooManyAlerts = errors.New( "too many alerts on this card" )
)

// CardAlerts returns one person's upcoming alerts for a card, soonest first.
func CardAlerts( store *db.Store , user_id uint64 , board_id uint64 , card_id uint64 ) ( alerts []time.Time ) {
	alerts = []time.Time{}
	if sub := getSubscription( store , user_id , subscriptionAlerts , board_id , card_id ); sub != nil { alerts = append( alerts , sub.Alerts... ) }
	return
}

// SetCardAlerts replaces one person's alerts for a card; an empty list clears
// them. A time already past is refused unless it was on the list before, so
// saving just as one goes off is not an error.
func SetCardAlerts( store *db.Store , user_id uint64 , board_id uint64 , card_id uint64 , times []time.Time , now time.Time ) ( alerts []time.Time , err error ) {
	key := subscriptionKey( user_id , subscriptionAlerts , board_id , card_id )
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		current := &Subscription{}
		if tx_err = tx.Get( db.BucketSubscriptions , key , current ); tx_err != nil && errors.Is( tx_err , db.ErrNotFound ) == false { return }
		tx_err = nil
		alerts = []time.Time{}
		for _ , at := range times {
			at = at.UTC().Truncate( time.Second )
			if containsTime( alerts , at ) { continue }
			if at.After( now ) == false {
				if containsTime( current.Alerts , at ) == false { return ErrAlertPast }
				// Still listed means the scheduler has yet to send it.
			}
			alerts = append( alerts , at )
		}
		if len( alerts ) > MaxCardAlerts { return ErrTooManyAlerts }
		tx_err = putAlertsTx( tx , user_id , board_id , card_id , alerts )
		return
	} )
	if err != nil { alerts = nil }
	return
}

func putAlertsTx( tx *db.Tx , user_id uint64 , board_id uint64 , card_id uint64 , alerts []time.Time ) ( err error ) {
	key := subscriptionKey( user_id , subscriptionAlerts , board_id , card_id )
	if len( alerts ) == 0 {
		err = tx.Delete( db.BucketSubscriptions , key )
		return
	}
	sort.Slice( alerts , func( i int , j int ) bool { return alerts[ i ].Before( alerts[ j ] ) } )
	err = tx.Put( db.BucketSubscriptions , key , &Subscription{ UserID: user_id , Kind: subscriptionAlerts , BoardID: board_id , CardID: card_id , Alerts: alerts } )
	return
}

func containsTime( values []time.Time , target time.Time ) ( result bool ) {
	for _ , value := range values {
		if value.Equal( target ) { return true }
	}
	return
}

// DueAlert is one alert whose time has come.
type DueAlert struct {
	UserID  uint64
	BoardID uint64
	CardID  uint64
	At      time.Time
}

// TakeDueAlerts removes every alert whose time has come and returns them. An
// alert is returned once: it is gone before anything is sent.
func TakeDueAlerts( store *db.Store , now time.Time ) ( due []DueAlert , err error ) {
	// Looked for without the writer, which is needed only when there are some.
	found := false
	err = store.ForEach( db.BucketSubscriptions , func() any { return &Subscription{} } , func( _ []byte , item any ) bool {
		for _ , at := range item.( *Subscription ).Alerts {
			if at.After( now ) == false { found = true }
		}
		return found == false
	} )
	if err != nil || found == false { return }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		due = nil
		changed := []*Subscription{}
		tx_err = tx.ForEach( db.BucketSubscriptions , func() any { return &Subscription{} } , func( _ []byte , item any ) bool {
			sub := item.( *Subscription )
			if sub.Kind != subscriptionAlerts { return true }
			left := []time.Time{}
			for _ , at := range sub.Alerts {
				if at.After( now ) {
					left = append( left , at )
				} else {
					due = append( due , DueAlert{ UserID: sub.UserID , BoardID: sub.BoardID , CardID: sub.CardID , At: at } )
				}
			}
			if len( left ) < len( sub.Alerts ) {
				sub.Alerts = left
				changed = append( changed , sub )
			}
			return true
		} )
		if tx_err != nil { return }
		for _ , sub := range changed {
			if tx_err = putAlertsTx( tx , sub.UserID , sub.BoardID , sub.CardID , sub.Alerts ); tx_err != nil { return }
		}
		return
	} )
	if err != nil { due = nil }
	return
}

// sendAlertsTx moves a card's alerts along when it is sent to another board,
// for the people who are on that board too.
func sendAlertsTx( tx *db.Tx , from CardEnd , dst *Board ) ( err error ) {
	moving := []*Subscription{}
	err = tx.ForEach( db.BucketSubscriptions , func() any { return &Subscription{} } , func( _ []byte , item any ) bool {
		if sub := item.( *Subscription ); sub.Kind == subscriptionAlerts && sub.BoardID == from.BoardID && sub.CardID == from.CardID { moving = append( moving , sub ) }
		return true
	} )
	if err != nil { return }
	for _ , sub := range moving {
		if err = deleteSubscriptionTx( tx , sub.UserID , subscriptionAlerts , from.BoardID , from.CardID ); err != nil { return }
		if dst.RoleOf( sub.UserID ) == "" { continue }
		if err = putAlertsTx( tx , sub.UserID , dst.ID , sub.CardID , sub.Alerts ); err != nil { return }
	}
	return
}
