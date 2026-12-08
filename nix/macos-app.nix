{
  lib,
  pkgsBuildBuild,
  crychic-unwrapped,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-app";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = with pkgsBuildBuild; [
    librsvg
    libicns
    rcodesign
  ];

  infoPlist = pkgsBuildBuild.replaceVars ../assets/contrib/macos/Info.plist.in {
    inherit (finalAttrs.passthru.unwrapped) appID version;
  };

  buildCommand = ''
    app=$out/Applications/Crychic.app
    install -Dm755 ${lib.getExe finalAttrs.passthru.unwrapped} $app/Contents/MacOS/crychic
    install -Dm644 "$infoPlist" $app/Contents/Info.plist

    # The darwin icon carries its own squircle.
    for size in 16 32 48 128 256 512 1024; do
      rsvg-convert -w $size -h $size ${../assets/logo/darwin/crychic.svg} -o icon-$size.png
    done
    mkdir -p $app/Contents/Resources
    png2icns $app/Contents/Resources/AppIcon.icns icon-*.png

    # Seal Info.plist and the icon too.
    rcodesign sign $app
  '';

  passthru.unwrapped = crychic-unwrapped;
})
