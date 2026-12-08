{
  lib,
  stdenvNoCC,
  pkgsBuildBuild,
  crychic-unwrapped,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-deb";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [ pkgsBuildBuild.dpkg ];

  buildCommand = ''
    root=crychic
    install -Dm755 ${lib.getExe finalAttrs.passthru.unwrapped} $root/usr/bin/crychic
    install -Dm644 -t $root/usr/share/applications \
      ${finalAttrs.passthru.unwrapped.desktopItem}/share/applications/*.desktop
    install -Dm644 ${../assets/logo/linux/hicolor/scalable/apps/crychic.svg} \
      $root/usr/share/icons/hicolor/scalable/apps/${finalAttrs.passthru.unwrapped.appID}.svg
    install -Dm644 ${../assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg} \
      $root/usr/share/icons/hicolor/symbolic/apps/${finalAttrs.passthru.unwrapped.appID}-symbolic.svg

    mkdir $root/DEBIAN
    (cd $root && find usr -type f -exec md5sum {} + | sort -k 2 > DEBIAN/md5sums)
    # Debian and Go name these architectures alike.
    substitute ${../assets/contrib/debian/control.in} $root/DEBIAN/control \
      --subst-var-by version ${finalAttrs.version} \
      --subst-var-by architecture ${stdenvNoCC.hostPlatform.go.GOARCH} \
      --subst-var-by installedSize $(du -sk --exclude=DEBIAN $root | cut -f1) \
      --subst-var-by description "${finalAttrs.passthru.unwrapped.meta.description}"

    mkdir $out
    dpkg-deb --root-owner-group --build $root $out/crychic.deb
  '';

  passthru.unwrapped = crychic-unwrapped;
})
