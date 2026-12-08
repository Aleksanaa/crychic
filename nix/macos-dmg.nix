{
  pkgsBuildBuild,
  crychic-app,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-dmg";
  inherit (finalAttrs.passthru.app) version;

  __structuredAttrs = true;

  nativeBuildInputs = [
    (pkgsBuildBuild.callPackage ./libdmg-hfsplus.nix { })
    pkgsBuildBuild.hfsprogs
    pkgsBuildBuild.libfaketime
  ];

  # Firefox's Linux DMG build: fill an HFS+ volume without mounting it.
  buildCommand = ''
    mkdir staging
    cp -r ${finalAttrs.passthru.app}/Applications/Crychic.app staging/
    chmod -R u+w,go-w staging
    ln -s /Applications staging/Applications

    # The tools stamp the current time.
    export TZ=UTC
    reproducible() { faketime -f "$(date -d @$SOURCE_DATE_EPOCH '+%F %T')" "$@"; }

    # Room for HFS+ metadata; free space compresses away.
    truncate -s $(( 2 * $(du -sk staging | cut -f1) ))K volume.hfs
    reproducible mkfs.hfsplus -v Crychic volume.hfs

    # Replace the random volume ID in both volume headers.
    id=$(printf %s ${finalAttrs.passthru.app} | sha256sum | head -c 16 | sed 's/../\\x&/g')
    for header in 1024 $(( $(stat -c %s volume.hfs) - 1024 )); do
      printf "$id" | dd of=volume.hfs bs=1 seek=$(( header + 104 )) conv=notrunc status=none
    done

    reproducible hfsplus --symlinks clone_link volume.hfs addall staging
    mkdir $out
    reproducible dmg --compression zlib build volume.hfs $out/Crychic.dmg
  '';

  passthru.app = crychic-app;
})
