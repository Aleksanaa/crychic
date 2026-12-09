{
  lib,
  stdenvNoCC,
  crychic-unwrapped,
  makeWrapper,
  copyDesktopItems,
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
  icu,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  src = lib.fileset.toSource {
    root = ../.;
    fileset = ../assets/logo/linux;
  };

  nativeBuildInputs = lib.optionals stdenvNoCC.hostPlatform.isLinux [
    copyDesktopItems
    makeWrapper
  ];

  desktopItems = lib.optionals stdenvNoCC.hostPlatform.isLinux [
    finalAttrs.passthru.unwrapped.desktopItem
  ];

  dontUnpack = stdenvNoCC.hostPlatform.isDarwin;
  dontConfigure = true;
  dontBuild = true;

  installPhase = ''
    runHook preInstall
  ''
  + lib.optionalString stdenvNoCC.hostPlatform.isLinux ''
    install -Dm644 assets/logo/linux/hicolor/scalable/apps/crychic.svg \
      $out/share/icons/hicolor/scalable/apps/${finalAttrs.passthru.unwrapped.appID}.svg
    install -Dm644 assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg \
      $out/share/icons/hicolor/symbolic/apps/${finalAttrs.passthru.unwrapped.appID}-symbolic.svg
    makeWrapper ${lib.getExe finalAttrs.passthru.unwrapped} $out/bin/crychic \
      --prefix LD_LIBRARY_PATH : "${lib.makeLibraryPath finalAttrs.passthru.runtimeLibs}"
  ''
  + lib.optionalString stdenvNoCC.hostPlatform.isDarwin ''
    mkdir -p $out/Applications $out/bin
    cp -a ${finalAttrs.passthru.unwrapped.app}/Applications/Crychic.app $out/Applications/Crychic.app

    cat > $out/bin/crychic << EOF
    #!${stdenvNoCC.shell}
    exec open -a "$out/Applications/Crychic.app" --args "\$@"
    EOF
    chmod +x $out/bin/crychic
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
      icu
    ];
  };

  meta = {
    inherit (finalAttrs.passthru.unwrapped.meta) description license;
    mainProgram = "crychic";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
})
