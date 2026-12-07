{
  lib,
  stdenv,
  buildGoModule,
  makeWrapper,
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
  inherit (stdenv.hostPlatform) isLinux;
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
    ];
  };

  vendorHash = "sha256-Oa8WOzU5yQXkGI71SoQ8wkQzVQByAJq+HTPXAn6Khls=";

  subPackages = [ "cmd/crychic" ];
  tags = [
    "goolm"
    "sqlite_fts5"
  ];
  # What the nsgo tool would link in from cmd/crychic/nsgo.yaml; without it
  # the window is titled "NSGo" and has no app ID.
  ldflags = [
    "-X github.com/nsgo-dev/nsgo/core.appName=Crychic"
    "-X github.com/nsgo-dev/nsgo/core.appID=moe.aleksana.crychic"
    "-X github.com/nsgo-dev/nsgo/core.appVersion=${finalAttrs.version}"
  ];
  env.CGO_ENABLED = "0";

  nativeBuildInputs = lib.optionals isLinux [ makeWrapper ];

  postInstall = lib.optionalString isLinux ''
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
