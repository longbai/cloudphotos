// The JSON request arrives over stdin. Never evaluate user-provided code.
ObjC.import('Foundation')
function run() {
    const data = $.NSFileHandle.fileHandleWithStandardInput.readDataToEndOfFile
    const r = JSON.parse(ObjC.unwrap($.NSString.alloc.initWithDataEncoding(data, $.NSUTF8StringEncoding)))
    const app = Application('com.apple.Photos')
    if (r.action === 'authorize') {
        app.selection()
        return '[]'
    }
    if (r.action === 'export') {
        app.export([resolve(r.ids[0])], {to:Path(r.files[0]),usingOriginals:!r.resource.startsWith('edited')})
        return '[]'
    }
    if (r.action === 'inspect')
        return JSON.stringify(app.selection().map(function(item) { return item.id().split('/')[0] }))
    function resolve(uuid) {
        const item = app.mediaItems.byId(uuid + '/L0/001')
        if (!item.exists() || item.id().split('/')[0].toUpperCase() !== uuid.toUpperCase())
            throw Error('Asset not found in active Photos library: ' + uuid)
        return item
    }
    if (r.action === 'show') {
        app.activate()
        if (r.container) {
            let obj = app
            r.folders.forEach(function(name,i) {
                const albums = i===r.folders.length-1 && r.container==='album'
                const list=(albums ? obj.albums : obj.folders).whose({name:name})()
                if (list.length!==1) throw Error('Missing or ambiguous container: '+name)
                obj=list[0]
            })
            app.spotlight(obj)
            return JSON.stringify([obj.id()])
        }
        app.spotlight(resolve(r.ids[0]))
        return JSON.stringify(r.ids)
    }
    let items = r.action === 'import' ? [] : r.ids.map(resolve)
    function albumNamed(name) {
        const matches = app.albums.whose({name: name})()
        if (matches.length > 1) throw Error('Ambiguous album: ' + name)
        return matches.length ? matches[0] : app.make({new:'album',withProperties:{name:name}})
    }
    const album = r.album ? albumNamed(r.album) : null

    if (r.action === 'import') {
        const options = {skipCheckDuplicates:false}
        if (album) options.into = album
        items = app.import(r.files.map(function(p) { return Path(p) }),options) || []
    } else if (album) app.add(items,{to:album})
    function addPath(path) {
        let parent = app
        path.forEach(function(name,i) {
            const last = i === path.length-1
            const matches = (last ? parent.albums : parent.folders).whose({name:name})()
            if (matches.length > 1) throw Error('Ambiguous container: ' + name)
            const spec = {new:last?'album':'folder',withProperties:{name:name}}
            if (parent !== app) spec.at = parent
            parent = matches.length ? matches[0] : app.make(spec)
        })
        app.add(items,{to:parent})
    }
    if (items.length && r.folders && r.folders.length) addPath(r.folders)
    if (items.length && r.album_paths) r.album_paths.forEach(addPath)
    if (items.length && r.albums) r.albums.forEach(function(name) { app.add(items,{to:albumNamed(name)}) })
    return JSON.stringify(items.map(function(item) {
        if (r.title !== undefined) item.name = r.title
        if (r.description !== undefined) item.description = r.description
        if (r.favorite !== undefined) item.favorite = r.favorite
        if (r.keywords !== undefined) item.keywords = r.merge ? Array.from(new Set((item.keywords() || []).concat(r.keywords))) : r.keywords
        if (r.location !== undefined) item.location = r.location
        if (r.date !== undefined) item.date = new Date(r.date)
        if (r.shift) item.date = new Date(item.date().getTime() + r.shift * 1000)
        return item.id().split('/')[0]
    }))
}
