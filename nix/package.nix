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
  gst_all_1,
  gsettings-desktop-schemas,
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
      --prefix LD_LIBRARY_PATH : "${lib.makeLibraryPath finalAttrs.passthru.runtimeLibs}" \
      --prefix XDG_DATA_DIRS : "${finalAttrs.passthru.gsettingsPath}" \
      --prefix GST_PLUGIN_SYSTEM_PATH_1_0 : "${
        lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" finalAttrs.passthru.gstPlugins
      }"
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
      # Video playback: GStreamer core, its app and video libraries, and
      # GstPlay from the bad plug-ins.
      gst_all_1.gstreamer
      gst_all_1.gst-plugins-base
      gst_all_1.gst-plugins-bad
    ];
    # GStreamer plug-ins that demux and decode video; gst-libav decodes
    # H.264 and AAC. Setting the plug-in path replaces GStreamer's default,
    # so it lists GStreamer's own core elements (filesrc, typefind) too.
    # GTK's file chooser aborts when no GSettings schemas are visible,
    # so the wrapper carries the schemas bundled with its GTK and the
    # desktop defaults nsgo reads. libadwaita ships none.
    gsettingsSchemas = lib.optionals stdenvNoCC.hostPlatform.isLinux [
      gtk4
      gsettings-desktop-schemas
    ];
    gsettingsPath = lib.optionalString stdenvNoCC.hostPlatform.isLinux (
      lib.concatStringsSep ":" (
        map (pkg: glib.getSchemaDataDirPath pkg) finalAttrs.passthru.gsettingsSchemas
      )
    );
    gstPlugins = lib.optionals stdenvNoCC.hostPlatform.isLinux [
      gst_all_1.gstreamer
      gst_all_1.gst-plugins-base
      gst_all_1.gst-plugins-good
      gst_all_1.gst-plugins-bad
      gst_all_1.gst-libav
    ];
  };

  meta = {
    inherit (finalAttrs.passthru.unwrapped.meta) description license;
    mainProgram = "crychic";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
})
