// The board page, for members (/b/<id>) and for guests holding a share link
// (/s/<credential>). It owns the loaded board, which view is showing, and
// the polling that picks up other people's changes. The views, the card
// editor, and the panels are separate files; this one only wires them.
//
// Every change goes to the server first and the board is then re-read. That
// costs one small GET per edit and buys a screen that never disagrees with
// the database -- important when several people edit the same board.
const BoardPage = {
  client: null,
  data: null,
  me: null,
  view: "kanban",
  dragging: false,
  loading: false,
  pollTimer: null,
  // What a staged board is showing: stage on every column, except one set to
  // a stage of its own (List.stage_view, see columnView), or "all" for the
  // one master list instead of the columns. Kept out of load(), which runs on
  // every poll; a fresh page starts on To do. The All list flips through the
  // stages too, and stays on the one it was left on.
  stage: "todo",
  allStage: "todo",
  // Columns flipped by their own stage buttons, by list id: this tab's alone,
  // and put back in step by the bar (setStage).
  columnStages: {},
  // The columns this person keeps collapsed, by list id. Read once, on the
  // first load, and this page's own from then on: a save moves no rev, so a
  // poll would otherwise bring back whatever was read before it.
  collapsed: null,
  collapseSaving: Promise.resolve(),
  // How big the board itself is drawn, 1 being normal: CSS zoom on
  // #board-root, so the navbar and dialogs keep their size. Per board, in
  // this browser; null until the first load reads it.
  zoom: null,
  // Each press multiplies or divides by ZOOM_FACTOR. No fixed list of
  // levels; only a floor (0 would draw nothing) and a ceiling (browsers stop
  // drawing sensibly beyond a few thousand percent).
  ZOOM_FACTOR: 1.1,
  ZOOM_MIN: 0.01,
  ZOOM_MAX: 50,

  views() {
    return { kanban: KanbanView , todo: TodoView , timeline: TimelineView , calendar: CalendarView };
  },

  async init() {
    try {
      await I18n.load();
      I18n.apply();
    } catch ( error ) {
      Dom.toast( "Could not load language file." , "error" );
      return;
    }
    Panel.bind();
    Markdown.init();

    try {
      await this.connect();
    } catch ( error ) {
      this.showFatal( error );
      return;
    }

    Dom.get( "settings-button" ).addEventListener( "click" , () => BoardSettings.open( this.context() ) );
    Dom.get( "archived-banner-button" ).addEventListener( "click" , () => this.unarchive() );
    Dom.get( "notes-button" ).addEventListener( "click" , () => BoardNotes.open( "notes" ) );
    Dom.get( "purpose-button" ).addEventListener( "click" , () => BoardNotes.open( "purpose" ) );
    Dom.get( "trash-button" ).addEventListener( "click" , () => Trash.open( this.context() ) );
    UserSettings.bind( () => this.me );

    // Every change made from this tab can be undone; see history.js.
    History.attach( this.client , () => this.data , () => this.load() );
    History.onChange = () => this.showHistory();
    History.bindKeys();
    Stages.bind();
    CalendarView.bindKeys();
    this.bindZoomKeys();
    Dom.get( "undo-button" ).addEventListener( "click" , () => History.undo() );
    Dom.get( "redo-button" ).addEventListener( "click" , () => History.redo() );

    await this.load();
    // /b/<board>/<column>/<ULID> opens that card: the ULID finds it, and
    // the column is only for reading. ?card=<id> is the older form, still
    // in notifications already sent. Either way, opening it rewrites the
    // address to the card's current path.
    const params = new URLSearchParams( window.location.search );
    const cardId = Number( params.get( "card" ) );
    if ( this.openUid && this.data ) {
      const card = this.data.cards.find( ( item ) => item.uid === this.openUid );
      if ( card ) this.openCard( card.id );
      else {
        Ui.toast( T( "errors.card_not_found" ) );
        this.showSlug();
      }
    } else if ( cardId ) this.openCard( cardId );
    this.startPolling();
  },

  // Decide who we are: a member by path /b/<id>, or a guest by /s/<token>.
  async connect() {
    const token = BoardApi.tokenFromPath( "/s/" );
    if ( token ) {
      this.client = await BoardApi.guest( token );
      this.me = { authenticated: false };
      // No account: the built-in themes, picked in this browser.
      Theme.loadGuest();
      Dom.show( Dom.get( "home-link" ) , false );
      // An edit link changes things, and a comment link signs what it
      // posts, so both are asked for a name -- a comment link only where
      // the board does not take anonymous comments.
      if ( this.client.info.mode === "edit" || ( this.client.info.mode === "comment" && !this.client.info.anon_comments ) ) await this.askGuestName();
      const info = this.client.info;
      const banner = Dom.get( "guest-banner" );
      Dom.text( banner , info.quick ? T( "share.banner_quick" ) : I18n.fill( info.mode === "edit" ? "share.banner_edit" : info.mode === "comment" ? "share.banner_comment" : "share.banner_view" , {
        label: info.label || ( info.list_title ? info.board_title + " › " + info.list_title : info.board_title ),
      } ) );
      Dom.show( banner , true );
      return;
    }
    // /b/<id> or /b/<slug>; the server takes either. Once the board is
    // loaded the client switches to the numeric ID, so renaming the slug
    // mid-session cannot strand it.
    const match = /^\/b\/([a-z0-9-]+)(?:\/[^/]+\/([0-9A-HJKMNP-TV-Z]{26}))?\/?$/.exec( window.location.pathname );
    if ( !match ) throw new Error( "board_not_found" );
    this.openUid = match[ 2 ] || "";
    this.me = await Api.me();
    if ( !this.me.authenticated ) {
      window.location.replace( "/" );
      throw new Error( "not authenticated" );
    }
    Dates.configure( this.me.display );
    LabelColors.set( this.me.display.label_colors );
    LabelColors.onChange = ( display ) => { this.me.display = display; };
    Theme.load( this.me );
    this.client = BoardApi.member( /^\d+$/.test( match[ 1 ] ) ? Number( match[ 1 ] ) : match[ 1 ] );
  },

  // A guest with an edit link is asked once (per browser) what to be called,
  // so edits read "Sam (guest)" rather than nobody.
  askGuestName() {
    let saved = "";
    try { saved = window.localStorage.getItem( "guest_name" ) || ""; } catch ( error ) { saved = ""; }
    if ( saved ) {
      this.client.guestName = saved;
      return Promise.resolve();
    }
    const dialog = Dom.get( "guest-name-dialog" );
    const form = Dom.get( "guest-name-form" );
    const input = Dom.get( "guest-name-input" );
    return new Promise( ( resolve ) => {
      const finish = () => {
        const name = input.value.trim().slice( 0 , 40 );
        this.client.guestName = name;
        try { if ( name ) window.localStorage.setItem( "guest_name" , name ); } catch ( error ) { /* not remembered */ }
        if ( dialog.open ) dialog.close();
        resolve();
      };
      form.addEventListener( "submit" , function ( event ) {
        event.preventDefault();
        finish();
      } );
      Dom.get( "guest-name-skip" ).addEventListener( "click" , finish );
      dialog.addEventListener( "cancel" , finish );
      dialog.showModal();
    } );
  },

  async load() {
    if ( this.loading ) return;
    this.loading = true;
    try {
      this.data = await this.client.board();
    } catch ( error ) {
      this.loading = false;
      if ( error.status === 404 ) {
        this.showFatal( error );
        return;
      }
      Ui.error( error );
      return;
    }
    this.loading = false;
    if ( !this.client.isGuest ) {
      this.client.boardId = this.data.board.id;
      this.showSlug();
    }
    if ( !this.collapsed ) this.collapsed = this.savedCollapsed();
    if ( this.zoom === null ) this.applyZoom( this.savedZoom() );
    if ( !this.viewChosen ) {
      this.viewChosen = true;
      let saved = "";
      try { saved = window.localStorage.getItem( "view:" + this.data.board.id ) || ""; } catch ( error ) { saved = ""; }
      this.view = this.views()[ saved ] ? saved : ( this.data.board.default_view || "kanban" );
    }
    this.render();
    CardModal.refresh( this.context() );
  },

  // Keep the address bar on the board's slug (/b/1 becomes /b/lab-work),
  // query string and all, and on the open card's path while one is open, so
  // a card that moved column shows its new one.
  showSlug() {
    if ( !this.data || this.client.isGuest ) return;
    const card = CardModal.cardId ? this.data.cards.find( ( item ) => item.id === CardModal.cardId ) : null;
    const path = ( card && this.cardPath( card ) ) || this.boardPath();
    const params = new URLSearchParams( window.location.search );
    params.delete( "card" );
    const search = params.toString() ? "?" + params.toString() : "";
    if ( window.location.pathname + window.location.search !== path + search ) window.history.replaceState( null , "" , path + search );
  },

  boardPath() {
    const board = this.data.board;
    return "/b/" + ( board.slug || board.id );
  },

  // Where a card opens: /b/<board>/<column>/<ULID>. Guests have no such
  // path (theirs is the share link), so for them it is "".
  cardPath( card ) {
    if ( !this.data || this.client.isGuest || !card.uid ) return "";
    const list = this.data.board.lists.find( ( item ) => item.id === card.list_id );
    return this.boardPath() + "/" + Ui.columnSlug( list ? list.title : "" ) + "/" + card.uid;
  },

  // ---- zoom -----------------------------------------------------------

  savedZoom() {
    let saved = 1;
    try { saved = Number( window.localStorage.getItem( "zoom:" + this.data.board.id ) ) || 1; } catch ( error ) { saved = 1; }
    return this.clampZoom( saved );
  },

  // Within bounds, rounded so repeated steps do not drift, and back to
  // exactly 1 when a step lands next to it.
  clampZoom( level ) {
    const clamped = Math.min( this.ZOOM_MAX , Math.max( this.ZOOM_MIN , level ) );
    const rounded = Math.round( clamped * 10000 ) / 10000;
    return Math.abs( rounded - 1 ) < 0.005 ? 1 : rounded;
  },

  applyZoom( level ) {
    this.zoom = level;
    Dom.get( "board-root" ).style.zoom = level === 1 ? "" : String( level );
  },

  setZoom( level ) {
    if ( !this.data || level === this.zoom ) return;
    this.applyZoom( level );
    try {
      if ( level === 1 ) window.localStorage.removeItem( "zoom:" + this.data.board.id );
      else window.localStorage.setItem( "zoom:" + this.data.board.id , String( level ) );
    } catch ( error ) { /* this tab only */ }
    Ui.toast( I18n.fill( "board.zoom_toast" , { percent: Math.round( level * 100 ) } ) , "ok" );
  },

  // Ctrl+Shift+= / ⇧⌘= zooms the board in, Ctrl+Shift+- / ⇧⌘- out, and
  // Ctrl+Shift+0 / ⇧⌘0 back to normal. Matched by key position (code), as
  // Shift changes the character (by the character only where no code is
  // given). Not while typing or with a dialog open.
  bindZoomKeys() {
    document.addEventListener( "keydown" , ( event ) => {
      if ( !( event.ctrlKey || event.metaKey ) || !event.shiftKey || event.altKey ) return;
      const code = event.code;
      const key = event.key;
      let step = null;
      if ( code === "Equal" || code === "NumpadAdd" || ( !code && ( key === "+" || key === "=" ) ) ) step = 1;
      else if ( code === "Minus" || code === "NumpadSubtract" || ( !code && ( key === "-" || key === "_" ) ) ) step = -1;
      else if ( code === "Digit0" || code === "Numpad0" || ( !code && ( key === "0" || key === ")" ) ) ) step = 0;
      if ( step === null ) return;
      const target = event.target;
      if ( target && target.closest && target.closest( "input, textarea, select, [contenteditable]:not([contenteditable=\"false\"])" ) ) return;
      if ( document.querySelector( "dialog[open]" ) ) return;
      event.preventDefault();
      const current = this.zoom || 1;
      const next = step === 0 ? 1 : this.clampZoom( step > 0 ? current * this.ZOOM_FACTOR : current / this.ZOOM_FACTOR );
      this.setZoom( next );
    } );
  },

  // What every view, panel, and the card editor is handed.
  context() {
    const data = this.data;
    const level = data ? data.access : "none";
    const page = this;
    return {
      data: data,
      board: data ? data.board : null,
      cards: data ? data.cards : [],
      people: data ? data.people : {},
      client: this.client,
      me: this.me,
      isGuest: this.client ? this.client.isGuest : false,
      // A viewer, or someone looking through a view link: the server reports
      // every board at view for them, and refuses the personal settings too.
      readOnly: !!this.me && this.me.role === "viewer",
      canEdit: level === "edit" || level === "manage",
      canManage: level === "manage",
      cardOnly: data ? data.card_only : false,
      // A card's public link: the card, and nothing of the board around it.
      quick: data ? !!data.quick : false,
      // A column share link: the one column is the whole board for them.
      listOnly: data ? !!data.list_only : false,
      // A board link showing only some columns: cards in those, nothing
      // board-wide (adding, moving or renaming columns, the trash).
      columnsOnly: data ? !!data.columns_only : false,
      // Either way the columns themselves are not theirs to change.
      fixedColumns: data ? !!( data.list_only || data.columns_only ) : false,
      // Open cards in a column the link shows by title only, or null for a
      // column whose cards can be read.
      hiddenCount( listId ) {
        const hidden = data && data.hidden_lists;
        if ( !hidden || hidden[ listId ] === undefined ) return null;
        return hidden[ listId ];
      },
      view: this.view,
      openCard( cardId ) { page.openCard( cardId ); },
      // The card's own link, absolute, or "" for a guest.
      cardLink( card ) {
        const path = page.cardPath( card );
        return path ? window.location.origin + path : "";
      },
      showPath() { page.showSlug(); },
      reload() { return page.load(); },
      setDragging( flag ) { page.dragging = flag; },
      // The board's zoom factor. Pointer distances are screen pixels, the
      // board's own lengths are before zoom: divide one by this to get the other.
      zoom() { return page.zoom || 1; },
      // A three-column board shows its first three open lists and nothing
      // else; the rest are kept, and come back when the layout is changed.
      // Someone shown a single column sees just that column either way.
      isThree() {
        return !!data && data.board.layout === "three" && !data.list_only;
      },
      // A staged board keeps its stages for someone shown a single column,
      // but the All list, being every list, is only for the whole board.
      isStaged() {
        return !!data && data.board.layout === "staged";
      },
      // A calendar board files its cards by day (CalendarView).
      isCalendar() {
        return !!data && data.board.layout === "calendar" && !data.list_only;
      },
      // Whether a card is on a shopping board or in a shopping column: the
      // same rule the server looks products up by (routes/products.go).
      isShopping( card ) {
        if ( !data ) return false;
        if ( data.board.shopping ) return true;
        const list = data.board.lists.find( function ( item ) { return item.id === card.list_id; } );
        return !!( list && list.shopping );
      },
      // Whether a card shows when it was last changed: its column's own
      // choice, or the board's (Board settings).
      showUpdated( card ) {
        const list = data.board.lists.find( function ( item ) { return item.id === card.list_id; } );
        if ( list && list.show_updated === "on" ) return true;
        if ( list && list.show_updated === "off" ) return false;
        return !!data.board.show_updated;
      },
      // Whether cards outside the All list show their rank (Board settings).
      showRank() {
        return this.isStaged() && !!data.board.show_rank;
      },
      showAll() {
        return this.isStaged() && !data.list_only && !data.card_only;
      },
      // The ranking is the whole board's, so a link showing some columns
      // cannot change it even where it edits their cards.
      canRank: ( level === "edit" || level === "manage" ) && !( data && ( data.list_only || data.columns_only ) ),
      isAllView() { return page.stage === "all" && this.showAll(); },
      boardStage() {
        if ( page.stage !== "all" ) return page.stage;
        return this.showAll() ? "all" : "todo";
      },
      stageIn( key ) { return page.stageOf( key ); },
      columnView( listId ) { return page.columnView( listId ); },
      columnTabs( list ) { return page.columnTabs( list ); },
      canCollapse() { return page.canCollapse(); },
      isCollapsed( listId ) { return page.canCollapse() && page.collapsed.indexOf( listId ) >= 0; },
      // Cards are numbered when the board says so, or, left to each person,
      // when their account does. A guest has no account to ask.
      numbered() {
        if ( !data ) return false;
        if ( data.board.numbering ) return data.board.numbering === "on";
        return !!( page.me && page.me.display && page.me.display.number_cards );
      },
      // Finished cards and ticked checklist items go to the top of their
      // list, and the add-card box sits above the cards: the board's choice
      // when it made one, else this person's account default.
      doneOnTop() { return this.placedOnTop( "done_placement" , "done_on_top" ); },
      addOnTop() { return this.placedOnTop( "add_placement" , "add_on_top" ); },
      placedOnTop( boardKey , accountKey ) {
        if ( !data ) return false;
        if ( data.board[ boardKey ] ) return data.board[ boardKey ] === "top";
        return !!( page.me && page.me.display && page.me.display[ accountKey ] );
      },
      // Grey status icons: this person's choice for this board, else their
      // account default.
      plainIcons() {
        if ( !data ) return false;
        if ( typeof data.me.plain_icons === "boolean" ) return data.me.plain_icons;
        return !!( page.me && page.me.display && page.me.display.plain_icons );
      },
      // On unless this person turned it off; a guest has no account, so on.
      swipeColumns() {
        return !( page.me && page.me.display && page.me.display.swipe_columns === false );
      },
      lists() {
        const open = data.board.lists.filter( function ( list ) { return !list.archived; } );
        return this.isThree() ? open.slice( 0 , 3 ) : open;
      },
      // A list's open cards, in order: what is counted, numbered, copied
      // and moved among.
      cardsIn( listId ) {
        return data.cards
          .filter( function ( card ) { return card.list_id === listId && !card.archived; } )
          .sort( function ( a , b ) { return a.position - b.position; } );
      },
      // The open cards a card is placed among: its day's on a calendar
      // board, its list's on any other.
      siblings( card ) {
        if ( !this.isCalendar() ) return this.cardsIn( card.list_id );
        const day = card.day || "";
        return data.cards
          .filter( function ( other ) { return ( other.day || "" ) === day && !other.archived; } )
          .sort( function ( a , b ) { return a.position - b.position; } );
      },
      // cardsIn and shownIn, for the one stage.
      cardsAt( listId , stage ) {
        return this.cardsIn( listId ).filter( function ( card ) { return Stages.of( card ) === stage; } );
      },
      shownAt( listId , stage ) {
        return this.shownIn( listId ).filter( function ( card ) { return Stages.of( card ) === stage; } );
      },
      // The All list: every open card of every list shown, ranked ones first
      // by place, the rest in board order after them.
      allCards() {
        const cards = [];
        this.lists().forEach( ( list ) => { this.cardsIn( list.id ).forEach( function ( card ) { cards.push( card ); } ); } );
        const ranked = cards.filter( function ( card ) { return card.rank_place > 0; } )
          .sort( function ( a , b ) { return a.rank_place - b.rank_place; } );
        return ranked.concat( cards.filter( function ( card ) { return !card.rank_place; } ) );
      },
      showArchived() { return page.showArchived(); },
      // What a column shows: its open cards, then -- with "Show archived"
      // on -- its archived ones, faded, after them.
      shownIn( listId ) {
        const open = this.cardsIn( listId );
        if ( !page.showArchived() ) return open;
        return open.concat( data.cards
          .filter( function ( card ) { return card.list_id === listId && card.archived; } )
          .sort( function ( a , b ) { return a.position - b.position; } ) );
      },
      card( cardId ) {
        return data.cards.find( function ( card ) { return card.id === cardId; } ) || null;
      },
      // Run a change, then re-read the board. Errors become a toast.
      async mutate( action ) {
        try {
          const result = await action();
          await page.load();
          return result;
        } catch ( error ) {
          Ui.error( error );
          await page.load();
          return null;
        }
      },
    };
  },

  // Archived for everyone: the server already answers read-only (access
  // "view"); this says why, and gives the owner the way back.
  showArchivedBanner( ctx ) {
    const board = ctx.board;
    const archived = !!board.archived_at && !ctx.quick;
    Dom.show( Dom.get( "archived-banner" ) , archived );
    if ( !archived ) return;
    Dom.text( Dom.get( "archived-banner-text" ) , board.archived_by
      ? I18n.fill( "board.archived_banner_by" , { name: board.archived_by , date: Dates.format( board.archived_at , false ) } )
      : T( "board.archived_banner" ) );
    Dom.show( Dom.get( "archived-banner-button" ) , !ctx.readOnly && !!( ctx.data.me && ctx.data.me.role === "owner" ) );
  },

  async unarchive() {
    try {
      await this.client.archive( false , "everyone" );
    } catch ( error ) {
      Ui.error( error );
      return;
    }
    Ui.toast( T( "home.unarchived" ) , "ok" );
    await this.load();
  },

  render() {
    const ctx = this.context();
    const board = ctx.board;
    // A public link is not told the board's name.
    const heading = ctx.quick ? T( "share.quick_heading" ) : board.title;
    document.title = heading + " · " + T( "app.title" );
    Markdown.renderInline( heading , Dom.get( "board-title" ) );
    Theme.setBoard( board.theme );
    document.body.className = "board-page color-" + ( board.color || "none" ) + ( ctx.plainIcons() ? " plain-status" : "" ) + ( ctx.swipeColumns() ? " swipe-columns" : "" );

    Dom.show( Dom.get( "settings-button" ) , !ctx.cardOnly );
    // The server leaves these out for a link showing only part of the board.
    Dom.show( Dom.get( "notes-button" ) , board.notes !== undefined );
    Dom.show( Dom.get( "purpose-button" ) , !!board.purpose_enabled );
    // The trash is the whole board's, so it is for board editors only.
    Dom.show( Dom.get( "trash-button" ) , ctx.canEdit && !ctx.cardOnly && !ctx.fixedColumns );
    Dom.show( Dom.get( "account-link" ) , !ctx.isGuest );
    Dom.show( Dom.get( "guest-settings-button" ) , ctx.isGuest );
    this.showArchivedBanner( ctx );
    this.showHistory();

    const root = Dom.get( "board-root" );
    const scroller = root.querySelector( ".scroll-x" );
    // Kept across a render with no scroller, so the All list hands the
    // columns back where they were.
    if ( scroller ) this.scrollLeft = scroller.scrollLeft;
    const scrollTop = window.scrollY;
    QuickAdd.remember( root );
    Dom.clear( root );
    Dom.clear( Dom.get( "stage-slot" ) );
    // On a calendar board the calendar is the board view: Todo and
    // Timeline stay as they are.
    const view = this.view === "kanban" && ctx.isCalendar() ? "calendar" : this.view;
    root.className = "board-root view-" + ( ctx.cardOnly ? "cards" : view );
    if ( ctx.cardOnly ) {
      CardOnlyView.render( root , ctx );
    } else {
      this.views()[ view ].render( root , ctx );
    }
    const restored = root.querySelector( ".scroll-x" );
    if ( restored && this.scrollLeft ) restored.scrollLeft = this.scrollLeft;
    window.scrollTo( 0 , scrollTop );
  },

  // "Show archived" is remembered per board, in this browser.
  showArchived() {
    if ( !this.data ) return false;
    try { return window.localStorage.getItem( "show_archived:" + this.data.board.id ) === "1"; } catch ( error ) { return false; }
  },

  setShowArchived( on ) {
    try { window.localStorage.setItem( "show_archived:" + this.data.board.id , on ? "1" : "0" ); } catch ( error ) { /* not remembered */ }
  },

  // How many archived cards the visible columns hold: what "Show archived"
  // (Board settings, View) would bring back.
  archivedCount( ctx ) {
    const shown = {};
    ctx.lists().forEach( function ( list ) { shown[ list.id ] = true; } );
    return ctx.cards.filter( function ( card ) { return card.archived && shown[ card.list_id ]; } ).length;
  },

  // The undo and redo buttons: there for anyone who can change something,
  // usable when there is something to undo or redo.
  showHistory() {
    const data = this.data;
    const canEdit = !!data && ( data.access === "edit" || data.access === "manage" ||
      data.cards.some( function ( card ) { return card.access === "edit"; } ) );
    const undo = Dom.get( "undo-button" );
    const redo = Dom.get( "redo-button" );
    Dom.show( undo , canEdit );
    Dom.show( redo , canEdit );
    undo.disabled = !History.canUndo();
    redo.disabled = !History.canRedo();
  },

  setView( view ) {
    if ( !this.views()[ view ] ) return;
    this.view = view;
    try { window.localStorage.setItem( "view:" + this.data.board.id , view ); } catch ( error ) { /* per-tab only */ }
    this.render();
  },

  // What column key, or "all", is showing; behind the All list, To do.
  stageOf( key ) {
    if ( key === "all" ) return this.allStage;
    return this.flippedStage( key ) || this.unflippedStage( key );
  },

  // What a column shows when nobody has pressed its own buttons.
  unflippedStage( key ) {
    return this.columnView( key ) || ( this.stage === "all" ? "todo" : this.stage );
  },

  // A column's own buttons' choice, while they are on show.
  flippedStage( key ) {
    const stage = this.columnStages[ key ];
    if ( !stage ) return "";
    const list = this.data.board.lists.find( function ( item ) { return item.id === key; } );
    return list && this.columnTabs( list ) ? stage : "";
  },

  // Whether a column has its own stage buttons: its own choice, or the
  // board's. Not where the bar is the only switch, as for columnView.
  columnTabs( list ) {
    if ( this.data.board.layout !== "staged" || Stages.singleColumn() || this.data.list_only || this.data.card_only ) return false;
    if ( list.stage_tabs === "on" ) return true;
    if ( list.stage_tabs === "off" ) return false;
    return !!this.data.board.stage_tabs;
  },

  // The stage a column is set to show whatever the bar says, or "" for none.
  // Not where the bar is the only way to see a column's other stages: a
  // phone's single column, or a link to just that column.
  columnView( listId ) {
    if ( Stages.singleColumn() || this.data.list_only ) return "";
    const list = this.data.board.lists.find( function ( item ) { return item.id === listId; } );
    return list ? list.stage_view || "" : "";
  },

  // A person on the board has a row for this, and it follows them around. A
  // guest has only this browser.
  syncsCollapsed() {
    // A viewer may not save it (403 view_only): this browser remembers it.
    if ( this.me && this.me.role === "viewer" ) return false;
    return Array.isArray( this.data.me.collapsed_lists );
  },

  savedCollapsed() {
    if ( this.syncsCollapsed() ) return this.data.me.collapsed_lists.slice();
    try {
      const saved = JSON.parse( window.localStorage.getItem( "collapsed:" + this.data.board.id ) || "[]" );
      return Array.isArray( saved ) ? saved : [];
    } catch ( error ) {
      return [];
    }
  },

  // Not on three columns, which always fit; a phone's single column, which
  // has no room beside it for a strip; or a link to just the one column.
  canCollapse() {
    return this.data.board.layout !== "three" && !Stages.singleColumn() && !this.data.list_only;
  },

  // Shown at once, then saved. The saves run one after another, each with the
  // whole list, so the last click is the one that stays.
  setCollapsed( listId , closed ) {
    this.collapsed = this.collapsed.filter( function ( id ) { return id !== listId; } );
    if ( closed ) this.collapsed.push( listId );
    this.render();
    const ids = this.collapsed.slice();
    if ( !this.syncsCollapsed() ) {
      try { window.localStorage.setItem( "collapsed:" + this.data.board.id , JSON.stringify( ids ) ); } catch ( error ) { /* not remembered */ }
      return;
    }
    this.collapseSaving = this.collapseSaving.then( () => this.client.setMyCollapsed( ids ) ).catch( function ( error ) { Ui.error( error ); } );
  },

  // Every column that follows the bar to stage.
  setStage( stage ) {
    this.stage = stage;
    this.columnStages = {};
    this.render();
  },

  // One column, from its own buttons. Back to what it would show anyway is
  // back in step.
  setColumnStage( key , stage ) {
    if ( stage === this.unflippedStage( key ) ) delete this.columnStages[ key ];
    else this.columnStages[ key ] = stage;
    this.render();
  },

  setAllStage( stage ) {
    this.allStage = stage;
    this.render();
  },

  // One stop along: To do, Doing, Done, then All's To do, Doing, Done.
  stepStage( delta ) {
    const ctx = this.context();
    if ( ctx.isAllView() ) {
      const index = Stages.order.indexOf( this.allStage ) + delta;
      if ( index < 0 ) this.setStage( "done" );
      else if ( index < Stages.order.length ) this.setAllStage( Stages.order[ index ] );
      return;
    }
    const stages = Stages.boardStages( ctx );
    const index = stages.indexOf( ctx.boardStage() ) + delta;
    this.setStage( stages[ Math.min( Math.max( index , 0 ) , stages.length - 1 ) ] );
  },

  openCard( cardId ) {
    CardModal.open( this.context() , cardId );
  },

  // Poll the board's revision; re-read only when it moved. Paused while the
  // tab is hidden or a drag is in progress, so a refresh never yanks a card
  // out from under someone's finger.
  startPolling() {
    this.pollTimer = window.setInterval( async () => {
      if ( document.hidden || this.dragging || this.loading || !this.data ) return;
      try {
        const stamp = await this.client.stamp();
        if ( stamp.rev !== this.data.board.rev ) await this.load();
      } catch ( error ) {
        if ( error.status === 404 || error.status === 401 ) {
          window.clearInterval( this.pollTimer );
          this.showFatal( error );
        }
      }
    } , 4000 );
    document.addEventListener( "visibilitychange" , () => {
      if ( !document.hidden && this.data ) this.load();
    } );
  },

  showFatal( error ) {
    const root = Dom.get( "board-root" );
    Dom.clear( root );
    const code = error && error.message ? error.message : "";
    root.appendChild( Dom.el( "section" , { class: "card card-body empty-state" , children: [
      Dom.el( "h2" , { text: T( "errors." + code ) || T( "errors.board_not_found" ) } ),
      Dom.el( "a" , { text: T( "nav.boards" ) , attrs: { href: "/" } } ),
    ] } ) );
  },
};

// Someone who reaches this board only through individual cards sees just
// those cards, each opening in the card editor.
const CardOnlyView = {
  render( root , ctx ) {
    const wrap = Dom.el( "section" , { class: "card-only" } );
    if ( !ctx.quick ) wrap.appendChild( Dom.el( "p" , { class: "muted" , text: T( "share.card_only_note" ) } ) );
    ctx.cards.forEach( function ( card ) {
      const button = Dom.el( "button" , { class: "card-face standalone" , attrs: { type: "button" } , on: { click: function ( event ) { if ( !event.target.closest( "a" ) ) ctx.openCard( card.id ); } } } );
      const title = Dom.el( "span" , { class: "card-title" } );
      Markdown.renderInline( card.title , title );
      button.appendChild( title );
      const meta = Dom.el( "div" , { class: "card-meta" } );
      [ CardBits.due( card ) , CardBits.checklist( card ) ].filter( Boolean ).forEach( function ( node ) { meta.appendChild( node ); } );
      if ( meta.childNodes.length ) button.appendChild( meta );
      wrap.appendChild( button );
    } );
    root.appendChild( wrap );
    // A single shared card opens straight away.
    if ( ctx.cards.length === 1 && !CardModal.cardId ) ctx.openCard( ctx.cards[ 0 ].id );
  },
};

document.addEventListener( "DOMContentLoaded" , function () {
  BoardPage.init();
} );
