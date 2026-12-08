{
  lib,
  stdenvNoCC,
  crychic-unwrapped,
  makeWrapper,
  copyDesktopItems,
  desktopToDarwinBundle,
  gtk4,
  libadwaita,
  graphene,
  glib,
  gdk-pixbuf,
  pango,
  cairo,
  fontconfig,
  freetype,
  libepoxy,
  libGL,
  libxkbcommon,
  wayland,
  libx11,
  libxcursor,
  libxi,
  libxrandr,
  libnotify,
  libpulseaudio,
  alsa-lib,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../assets/logo/linux
      ../assets/logo/darwin
    ];
  };

  nativeBuildInputs = [
    copyDesktopItems
  ]
  ++ lib.optionals stdenvNoCC.hostPlatform.isLinux [ makeWrapper ]
  ++ lib.optionals stdenvNoCC.hostPlatform.isDarwin [ desktopToDarwinBundle ];

  desktopItems = [ finalAttrs.passthru.unwrapped.desktopItem ];

  dontConfigure = true;
  dontBuild = true;

  installPhase = ''
    runHook preInstall

    install -Dm644 ${
      # The darwin icon carries its own squircle.
      if stdenvNoCC.hostPlatform.isDarwin then
        "assets/logo/darwin/crychic.svg"
      else
        "assets/logo/linux/hicolor/scalable/apps/crychic.svg"
    } $out/share/icons/hicolor/scalable/apps/${finalAttrs.passthru.unwrapped.appID}.svg
    install -Dm644 assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg \
      $out/share/icons/hicolor/symbolic/apps/${finalAttrs.passthru.unwrapped.appID}-symbolic.svg
  ''
  + lib.optionalString stdenvNoCC.hostPlatform.isLinux ''
    makeWrapper ${lib.getExe finalAttrs.passthru.unwrapped} $out/bin/crychic \
      --prefix LD_LIBRARY_PATH : "${lib.makeLibraryPath finalAttrs.passthru.runtimeLibs}"
  ''
  + lib.optionalString stdenvNoCC.hostPlatform.isDarwin ''
    mkdir -p $out/bin
    ln -s ${lib.getExe finalAttrs.passthru.unwrapped} $out/bin/crychic
  ''
  + ''
    runHook postInstall
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    # Loaded with dlopen at runtime because the build has CGO disabled.
    runtimeLibs = lib.optionals stdenvNoCC.hostPlatform.isLinux [
      gtk4
      libadwaita
      graphene
      glib
      gdk-pixbuf
      pango
      cairo
      fontconfig
      freetype
      libepoxy
      libGL
      libxkbcommon
      wayland
      libx11
      libxcursor
      libxi
      libxrandr
      libnotify
      libpulseaudio
      alsa-lib
    ];
  };

  meta = {
    inherit (finalAttrs.passthru.unwrapped.meta) description license;
    mainProgram = "crychic";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
})
