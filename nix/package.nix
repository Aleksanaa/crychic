{
  lib,
  stdenv,
  buildGoModule,
  makeWrapper,
  makeDesktopItem,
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

let
  inherit (lib.fileset) toSource unions;
  inherit (stdenv.hostPlatform) isLinux isDarwin;
  appID = "moe.aleksana.crychic";
  # The macOS artwork already carries the platform's squircle and margins.
  appIcon =
    if isDarwin then
      "assets/logo/darwin/crychic.svg"
    else
      "assets/logo/linux/hicolor/scalable/apps/crychic.svg";
in
buildGoModule (finalAttrs: {
  pname = "crychic";
  version = "0.1.0";

  __structuredAttrs = true;

  src = toSource {
    root = ../.;
    fileset = unions [
      ../cmd
      ../internal
      ../go.mod
      ../go.sum
      ../assets/logo/linux
      ../assets/logo/darwin
    ];
  };

  vendorHash = "sha256-Bsn+iT2iaH7zU3VSwV/ugphSUKq/+ynIdP0mhnzUKak=";

  subPackages = [ "cmd/crychic" ];
  tags = [
    "goolm"
    "sqlite_fts5"
  ];
  # What the nsgo tool would link in from cmd/crychic/nsgo.yaml; without it
  # the window is titled "NSGo" and has no app ID.
  ldflags = [
    "-X github.com/nsgo-dev/nsgo/core.appName=Crychic"
    "-X github.com/nsgo-dev/nsgo/core.appID=${appID}"
    "-X github.com/nsgo-dev/nsgo/core.appVersion=${finalAttrs.version}"
  ];
  env.CGO_ENABLED = "0";

  nativeBuildInputs = [
    copyDesktopItems
  ]
  ++ lib.optionals isLinux [ makeWrapper ]
  ++ lib.optionals isDarwin [ desktopToDarwinBundle ];

  desktopItems = [
    (makeDesktopItem {
      name = appID;
      desktopName = "Crychic";
      comment = finalAttrs.meta.description;
      exec = "crychic";
      icon = appID;
      startupWMClass = appID;
      categories = [
        "Network"
        "InstantMessaging"
        "Chat"
      ];
    })
  ];

  postInstall = ''
    install -Dm644 ${appIcon} $out/share/icons/hicolor/scalable/apps/${appID}.svg
    install -Dm644 assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg \
      $out/share/icons/hicolor/symbolic/apps/${appID}-symbolic.svg
  ''
  + lib.optionalString isLinux ''
    wrapProgram $out/bin/crychic \
      --prefix LD_LIBRARY_PATH : "${lib.makeLibraryPath finalAttrs.passthru.runtimeLibs}"
  '';

  passthru = {
    # Loaded with dlopen at runtime because the build has CGO disabled.
    runtimeLibs = lib.optionals isLinux [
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
    description = "Crychic Matrix client";
    license = lib.licenses.agpl3Plus;
    mainProgram = "crychic";
  };
})
