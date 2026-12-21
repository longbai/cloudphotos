#import <Photos/Photos.h>

// Optional macOS selectors. Call only after testing availability at runtime.
@interface PHPhotoLibrary (ApplePhotosOptional)
- (nullable instancetype)initWithPhotoLibraryURL:(NSURL * _Nonnull)url NS_SWIFT_NAME(init(alternateURL:));
- (BOOL)openAndWaitWithUpgrade:(BOOL)upgrade error:(NSError * _Nullable * _Nullable)error NS_SWIFT_NAME(openLibrary(upgrade:));
@end
