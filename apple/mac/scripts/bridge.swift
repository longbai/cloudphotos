import AppKit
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
    guard args.count == 4 else { fail("Expected resource, UUID, output directory and database") }
    let options = PHFetchOptions()
    options.includeHiddenAssets = true
    options.includeAssetSourceTypes = [.typeUserLibrary, .typeCloudShared, .typeiTunesSynced]
    let id = args[1]
    guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [id + "/L0/001",id], options: options).firstObject
        else { fail("UUID not found in the system Photos library: " + id) }
    if command == "thumb" || command == "large" {
        // Request a display image, never an original resource. Run on the worker queue.
        let edge: CGFloat = command == "large" ? 1920 : 320
        let request = PHImageRequestOptions()
        request.isSynchronous = true
        request.isNetworkAccessAllowed = true
        request.deliveryMode = .highQualityFormat
        request.resizeMode = .fast
        var output: Data?
        var failure: Error?
        PHImageManager.default().requestImage(for: asset, targetSize: CGSize(width: edge, height: edge),
                                              contentMode: .aspectFit, options: request) { image, info in
            failure = info?[PHImageErrorKey] as? Error
            guard let pixels = image?.cgImage(forProposedRect: nil, context: nil, hints: nil) else { return }
            output = NSBitmapImageRep(cgImage: pixels).representation(using: .png, properties: [:])
        }
        if let error = failure { throw error }
        guard let data = output else { fail("PhotoKit preview unavailable") }
        FileHandle.standardOutput.write(data)
        return
    }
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
guard let operation = args.first, ["thumb", "large", "authorize", "smart", "shared", "original", "edited", "live", "edited-live", "aae", "list", "raw"].contains(operation)
    else { fail("Unsupported Photos operation") }
// PhotoKit uses readWrite for fetching existing assets. This helper only reads.
PHPhotoLibrary.requestAuthorization(for: .readWrite) { status in
    guard status == .authorized || status == .limited else { fail("Photos access denied") }
    DispatchQueue.global().async {
        do { try run(args); exit(0) } catch { fail(error.localizedDescription) }
    }
}
dispatchMain()
