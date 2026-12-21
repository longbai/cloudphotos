import Foundation
import Photos
import UniformTypeIdentifiers

func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(1)
}

func run(_ args: [String]) throws {
    guard let command = args.first else { fail("Missing operation") }
    let alternate = (command=="smart" || command=="shared") && args.count==3 && args[1]=="true"
    let library: PHPhotoLibrary
    if alternate {
        let url = URL(fileURLWithPath:args[2]).deletingLastPathComponent().deletingLastPathComponent()
        guard PHPhotoLibrary.instancesRespond(to:NSSelectorFromString("initWithPhotoLibraryURL:")),
              PHPhotoLibrary.instancesRespond(to:NSSelectorFromString("openAndWaitWithUpgrade:error:")),
              PHFetchOptions.instancesRespond(to:NSSelectorFromString("setPhotoLibrary:")),
              let opened = PHPhotoLibrary(alternateURL:url) else { fail("Alternate library access unavailable") }
        try opened.openLibrary(upgrade:false)
        library = opened
    } else { library = PHPhotoLibrary.shared() }
    // Some Photos builds expose the system URL only through an Objective-C getter.
    // Never assume the active library is also the system library.
    if let expected = args.last, args.count > 1, !expected.isEmpty {
        let wanted = URL(fileURLWithPath: expected).resolvingSymlinksInPath()
        var verified = false
        for key in ["photoLibraryURL","libraryURL"] where library.responds(to: NSSelectorFromString(key)) {
            if let root = library.value(forKey:key) as? URL {
                verified = root.appendingPathComponent("database/Photos.sqlite").resolvingSymlinksInPath().path == wanted.path
                break
            }
        }
        if !verified { fail("Cannot confirm system library matches " + expected) }
    }
    if command == "authorize" { return }
    if command == "edit", args.count == 8 {
        let options = PHFetchOptions()
        options.includeHiddenAssets = true
        guard let asset = PHAsset.fetchAssets(withLocalIdentifiers:[args[1]+"/L0/001",args[1]],options:options).firstObject else { fail("Missing asset") }
        var album: PHAssetCollection?
        if !args[5].isEmpty {
            let albums = PHAssetCollection.fetchAssetCollections(with:.album,subtype:.albumRegular,options:nil)
            albums.enumerateObjects { collection,_,_ in
                if collection.localizedTitle == args[5] {
                    if album != nil { fail("Ambiguous album name") }
                    album = collection
                }
            }
        }
        let added = ISO8601DateFormatter().date(from:args[6])
        if !args[6].isEmpty && (added == nil || !PHAssetChangeRequest.instancesRespond(to:NSSelectorFromString("setAddedDate:"))) {
            fail("Added date editing unavailable")
        }
        let date = ISO8601DateFormatter().date(from:args[2])
        let zone = TimeZone(identifier:args[3])
        if !args[2].isEmpty && date == nil { fail("Invalid date") }
        if !args[3].isEmpty {
            guard zone != nil else { fail("Invalid time zone") }
            #if compiler(>=6.4)
            guard #available(macOS 27.3, *) else { fail("Native time zone editing needs macOS 27.3") }
            #else
            fail("Native time zone editing needs a newer SDK")
            #endif
        }
        try library.performChangesAndWait {
            let req = PHAssetChangeRequest(for:asset)
            if let d = date { req.creationDate = d }
            if let value = added { req.setValue(value,forKey:"addedDate") }
            if args[4] == "true" { req.location = nil }
            if let collection = album {
                guard let update = PHAssetCollectionChangeRequest(for:collection) else { fail("Cannot edit album") }
                update.removeAssets([asset] as NSArray)
            }
            #if compiler(>=6.4)
            if #available(macOS 27.3, *), let z = zone { req.timeZone = z }
            #endif
        }
        return
    }
    if command == "smart" || command == "shared" {
        let fetch = PHFetchOptions()
        if alternate { fetch.setValue(library,forKey:"photoLibrary") }
        let collections = command == "smart"
            ? PHAssetCollection.fetchAssetCollections(with: .smartAlbum, subtype: .any, options: fetch)
            : PHAssetCollection.fetchAssetCollections(with: .album, subtype: .albumCloudShared, options: fetch)
        var result = [String: Set<String>]()
        collections.enumerateObjects { album, _, _ in
            let name = album.localizedTitle ?? album.localIdentifier
            let options = PHFetchOptions()
            if alternate { options.setValue(library,forKey:"photoLibrary") }
            options.includeAssetSourceTypes = [.typeUserLibrary, .typeCloudShared, .typeiTunesSynced]
            let assets = PHAsset.fetchAssets(in: album, options: options)
            var ids = Set<String>()
            assets.enumerateObjects { asset, _, _ in
                ids.insert(String(asset.localIdentifier.prefix(while: { $0 != "/" })))
            }
            result[name, default: []].formUnion(ids)
        }
        FileHandle.standardOutput.write(try JSONEncoder().encode(result.mapValues { $0.sorted() }))
        return
    }
    if command == "create" && args.count == 8 {
        let original = URL(fileURLWithPath: args[1])
        let movie = UTType(filenameExtension: original.pathExtension)?.conforms(to: .movie) ?? false
        var files: [(PHAssetResourceType, URL)] = [(movie ? .video : .photo, original)]
        let additional: [PHAssetResourceType] = [.pairedVideo, movie ? .fullSizeVideo : .fullSizePhoto, .alternatePhoto, .fullSizePairedVideo, .adjustmentData]
        for (index, kind) in additional.enumerated() where !args[index+2].isEmpty {
            files.append((kind,URL(fileURLWithPath:args[index+2])))
        }
        // Supply a reversible rendered edit when no Apple adjustment packet exists.
        if !args[3].isEmpty && args[6].isEmpty {
            let packet: [String:Any] = ["adjustmentFormatIdentifier":"com.longbai.applephotos.restore",
                "adjustmentFormatVersion":"1.0","adjustmentData":Data("rendered".utf8),"adjustmentBaseVersion":0]
            let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString+".AAE")
            try PropertyListSerialization.data(fromPropertyList:packet,format:.xml,options:0).write(to:url,options:.withoutOverwriting)
            files.append((.adjustmentData,url))
        }
        defer { if args[6].isEmpty, let last=files.last, last.0 == .adjustmentData { try? FileManager.default.removeItem(at:last.1) } }
        guard PHAssetCreationRequest.supportsAssetResourceTypes(files.map { NSNumber(value:$0.0.rawValue) }) else {
            throw NSError(domain:"Unsupported PhotoKit resource combination",code:1)
        }
        var identifier: String?
        try library.performChangesAndWait {
            let request = PHAssetCreationRequest.forAsset()
            for (type,url) in files { request.addResource(with:type,fileURL:url,options:nil) }
            identifier = request.placeholderForCreatedAsset?.localIdentifier
        }
        guard let id = identifier else { fail("Import produced no identifier") }
        print(String(id.prefix(while: { $0 != "/" })))
        return
    }
    guard args.count == 4 else { fail("Expected resource, UUID, output directory and database") }
    let options = PHFetchOptions()
    options.includeHiddenAssets = true
    options.includeAssetSourceTypes = [.typeUserLibrary, .typeCloudShared, .typeiTunesSynced]
    let id = args[1]
    guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [id + "/L0/001",id], options: options).firstObject
        else { fail("UUID not found in the system Photos library: " + id) }
    let types: [PHAssetResourceType]
    switch command {
    case "original": types = [.photo, .video]
    case "edited": types = [.fullSizePhoto, .fullSizeVideo]
    case "live": types = [.pairedVideo]
    case "edited-live": types = [.fullSizePairedVideo]
    case "aae": types = [.adjustmentData]
    case "list":
        let kinds: [PHAssetResourceType:String] = [.fullSizePairedVideo:"edited-live",.adjustmentData:"aae",.alternatePhoto:"raw",.pairedVideo:"live",.fullSizePhoto:"edited",.fullSizeVideo:"edited"]
        let found = PHAssetResource.assetResources(for:asset).compactMap { kinds[$0.type] }
        FileHandle.standardOutput.write(try JSONEncoder().encode(found))
        return
    case "raw": types = [.alternatePhoto]
    default: fail("Invalid resource type")
    }
    let resources = PHAssetResource.assetResources(for: asset)
    guard let resource = resources.first(where: { types.contains($0.type) }) else {
        fail("No " + command + " resource for " + id)
    }
    let ext = command == "aae" ? "AAE" : UTType(resource.uniformTypeIdentifier)?.preferredFilenameExtension
        ?? (resource.originalFilename as NSString).pathExtension
    guard !ext.isEmpty && ext.allSatisfy({ $0.isLetter || $0.isNumber }) else { fail("Invalid extension") }
    let url = URL(fileURLWithPath: args[2]).appendingPathComponent("download." + ext)
    let request = PHAssetResourceRequestOptions()
    request.isNetworkAccessAllowed = true
    let done = DispatchSemaphore(value: 0)
    PHAssetResourceManager.default().writeData(for: resource, toFile: url, options: request) { error in
        if let error = error { fail(error.localizedDescription) }
        done.signal()
    }
    done.wait()
    print(url.lastPathComponent)
    withExtendedLifetime(library) {}
}

let args = Array(CommandLine.arguments.dropFirst())
if args.count==2 && args[0]=="reference" {
    do {
        let data = try Data(contentsOf:URL(fileURLWithPath:args[1]))
        var stale = false
        var url = try URL(resolvingBookmarkData:data,options:[.withoutUI,.withoutMounting],relativeTo:nil,bookmarkDataIsStale:&stale)
        guard url.isFileURL else { fail("Expected file bookmark") }
        if try url.resourceValues(forKeys:[.isAliasFileKey]).isAliasFile == true {
            url = try URL(resolvingAliasFileAt:url,options:[.withoutUI,.withoutMounting])
        }
        guard url.isFileURL else { fail("Expected file alias") }
        print(url.resolvingSymlinksInPath().path)
        exit(0)
    } catch { fail(error.localizedDescription) }
}
if args == ["check"] { exit(0) }
PHPhotoLibrary.requestAuthorization(for: .readWrite) { status in
    guard status == .authorized || status == .limited else { fail("Photos access denied") }
    DispatchQueue.global().async {
        do { try run(args); exit(0) } catch { fail(error.localizedDescription) }
    }
}
dispatchMain()
