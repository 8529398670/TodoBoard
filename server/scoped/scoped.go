// Package scoped is how the app's own background work -- notifications,
// due reminders, Google Calendar sync -- reaches an instance's database
// without holding one (spec INST-7, INST-9).
//
// Work that starts in a request carries the request's scope (store.Scope()),
// never the *db.Store: an instance's database may be closed between the
// request and the work (instances.max_open, archiving, a restore), so the
// work borrows it again by scope when it runs, and gives it back after.
package scoped

import (
	errors "errors"

	db "todoboard/server/db"
	instances "todoboard/server/instances"
)

// Stores is every database background work may borrow.
type Stores interface {
	// Open borrows the database of a scope: an instance id, or "c" for
	// control.db. release gives it back and is never nil.
	Open( scope string ) ( store *db.Store , release func() , err error )
	// Each visits every active instance's database in turn. One failing,
	// even by panicking, does not stop the rest; failures are by instance id.
	Each( visit func( store *db.Store ) error ) ( failures map[string]error )
}

// New is Stores over the server's instances.
func New( manager *instances.Manager ) ( stores Stores ) {
	stores = &managed{ manager: manager }
	return
}

type managed struct {
	manager *instances.Manager
}

func ( stores *managed ) Open( scope string ) ( store *db.Store , release func() , err error ) {
	release = func() {}
	switch {
	case scope == instances.ControlScope:
		store = stores.manager.Control()
	case instances.ValidIID( scope ):
		store , release , err = stores.manager.Acquire( scope )
		if err != nil { release = func() {} }
	default:
		err = instances.ErrUnknown
	}
	return
}

func ( stores *managed ) Each( visit func( store *db.Store ) error ) ( failures map[string]error ) {
	failures = stores.manager.Each( func( _ instances.Instance , store *db.Store ) error {
		return visit( store )
	} )
	return
}

// Single is Stores over one database, for tests and tools: it opens only
// that database's own scope.
func Single( store *db.Store ) ( stores Stores ) {
	stores = &single{ store: store }
	return
}

type single struct {
	store *db.Store
}

// ErrOtherScope is Single asked for a scope that is not its database's.
var ErrOtherScope = errors.New( "scoped: not this database's scope" )

func ( stores *single ) Open( scope string ) ( store *db.Store , release func() , err error ) {
	release = func() {}
	if scope != stores.store.Scope() {
		err = ErrOtherScope
		return
	}
	store = stores.store
	return
}

func ( stores *single ) Each( visit func( store *db.Store ) error ) ( failures map[string]error ) {
	failures = map[string]error{}
	func() {
		defer func() {
			if recovered := recover(); recovered != nil { failures[ stores.store.Scope() ] = errors.New( "panic" ) }
		}()
		if err := visit( stores.store ); err != nil { failures[ stores.store.Scope() ] = err }
	}()
	return
}
