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
    throw Error('Unsupported Photos operation')
}
