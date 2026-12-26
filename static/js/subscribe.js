// Per-board and per-card notification subscriptions. Each overrides the
// person's defaults (set on the account page) for that board or card; "use
// my defaults" removes the override again. The server resolves card, then
// board, then defaults -- the "source" it reports says which one applied.
const Subscribe = {
  openBoard( ctx , back ) {
    Panel.open( "notify.board_title" , ( body ) => {
      // render redraws body from scratch, so it gets a box of its own below
      // the back button.
      const box = Dom.el( "div" );
      body.appendChild( box );
      this.render( box , {
        load: function () { return ctx.client.boardSubscription(); },
        save: function ( events ) { return ctx.client.setBoardSubscription( events ); },
        intro: T( "notify.board_intro" ),
        activity: true,
      } );
    } , back );
  },

  openCard( ctx , card ) {
    Panel.open( "notify.card_title" , ( body ) => {
      // Each part redraws itself, so each gets a box of its own.
      const alerts = Dom.el( "section" , { class: "card-section" } );
      const events = Dom.el( "div" );
      body.appendChild( alerts );
      body.appendChild( Dom.el( "section" , { class: "card-section" , children: [ Dom.el( "h3" , { text: T( "notify.other_heading" ) } ) , events ] } ) );
      this.renderAlerts( alerts , ctx , card );
      this.render( events , {
        load: function () { return ctx.client.cardSubscription( card.id ); },
        save: function ( events ) { return ctx.client.setCardSubscription( card.id , events ); },
        intro: I18n.fill( "notify.card_intro" , { card: card.title } ),
      } );
    } );
  },

  // The exact times this person asked to be alerted about the card.
  async renderAlerts( box , ctx , card ) {
    let state;
    try {
      state = await ctx.client.cardAlerts( card.id );
    } catch ( error ) {
      Ui.error( error );
      return;
    }
    // Read again before each save: one may have gone off, and left the list,
    // while the panel was open.
    const change = async ( edit , done ) => {
      try {
        const current = await ctx.client.cardAlerts( card.id );
        await ctx.client.setCardAlerts( card.id , edit( current.at ) );
        if ( done ) Ui.toast( done , "ok" );
        this.renderAlerts( box , ctx , card );
      } catch ( error ) { Ui.error( error ); }
    };

    Dom.clear( box );
    box.appendChild( Dom.el( "h3" , { text: T( "notify.alerts_heading" ) } ) );
    box.appendChild( Dom.el( "p" , { class: "muted" , text: T( "notify.alerts_intro" ) } ) );
    if ( state.at.length ) {
      const list = Dom.el( "div" , { class: "people" } );
      state.at.forEach( function ( at ) {
        const text = Dates.formatter( { weekday: "short" , month: "short" , day: "numeric" , year: "numeric" , hour: "numeric" , minute: "2-digit" } ).format( new Date( at ) );
        list.appendChild( Dom.el( "span" , { class: "alert-chip" , children: [
          Dom.el( "span" , { text: text } ),
          Ui.closeButton( I18n.fill( "notify.alert_remove" , { time: text } ) , function () {
            change( function ( times ) { return times.filter( function ( other ) { return other !== at; } ); } );
          } , "btn-close-small" ),
        ] } ) );
      } );
      box.appendChild( list );
    } else {
      box.appendChild( Dom.el( "p" , { class: "muted" , text: T( "notify.alerts_none" ) } ) );
    }

    const day = Dom.el( "input" , { class: "form-control" , attrs: { type: "date" , min: Dates.isoDay( Dates.today() ) } } );
    const time = Dom.el( "input" , { class: "form-control" , attrs: { type: "time" } } );
    day.value = Dates.isoDay( Dates.today() );
    box.appendChild( Dom.el( "div" , { class: "date-pair" , children: [ Ui.field( "notify.alert_day" , day ) , Ui.field( "notify.alert_time" , time ) ] } ) );
    box.appendChild( Dom.el( "div" , { class: "row-actions alert-actions" , children: [ Ui.button( "notify.alert_add" , function () {
      if ( !day.value || !time.value ) {
        Ui.toast( T( "notify.alert_incomplete" ) , "error" );
        return;
      }
      const at = Dates.fromInputs( day.value , time.value ).toISOString();
      change( function ( times ) { return times.concat( [ at ] ); } , T( "notify.alert_added" ) );
    } , "small" ) ] } ) );
  },

  async render( body , source ) {
    Dom.clear( body );
    let state;
    try {
      state = await source.load();
    } catch ( error ) {
      Ui.error( error );
      return;
    }
    if ( !state.push_enabled ) body.appendChild( Dom.el( "p" , { class: "alert alert-warning" , text: T( "notify.server_off" ) } ) );
    else if ( !state.can_receive ) {
      body.appendChild( Dom.el( "p" , { class: "alert alert-warning" , children: [
        Dom.el( "span" , { text: T( "notify.no_key" ) + " " } ),
        Dom.el( "a" , { text: T( "notify.account_link" ) , attrs: { href: "/#notifications" } } ),
      ] } ) );
    }
    body.appendChild( Dom.el( "p" , { class: "muted" , text: source.intro } ) );

    const events = Object.assign( {} , state.events );
    const fields = Dom.el( "div" , { class: "check-list" } );
    [ "due" , "assigned" , "changes" ].forEach( function ( name ) {
      fields.appendChild( Ui.checkbox( "notify.event_" + name , events[ name ] , function ( checked ) { events[ name ] = checked; } ) );
    } );
    // All activity is a board's: a card has no activity of its own to follow.
    if ( source.activity ) {
      fields.appendChild( Ui.checkbox( "notify.event_activity" , events.activity , function ( checked ) { events.activity = checked; } ) );
      fields.appendChild( Dom.el( "p" , { class: "muted small-print" , text: T( "notify.activity_hint" ) } ) );
    }
    body.appendChild( fields );
    body.appendChild( Dom.el( "p" , { class: "muted" , text: T( "notify.source_" + state.source ) } ) );
    body.appendChild( Dom.el( "div" , { class: "row-actions" , children: [
      Dom.el( "button" , { class: Ui.buttonClass( "small" ) , text: T( "board.save" ) , attrs: { type: "button" } , on: { click: async () => {
        try {
          await source.save( events );
          Ui.toast( T( "notify.saved" ) , "ok" );
          this.render( body , source );
        } catch ( error ) { Ui.error( error ); }
      } } } ),
      Ui.button( "notify.use_defaults" , async () => {
        try {
          await source.save( null );
          this.render( body , source );
        } catch ( error ) { Ui.error( error ); }
      } ),
    ] } ) );
  },
};
