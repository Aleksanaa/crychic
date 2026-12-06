{ ... }:
{
  perSystem =
    { pkgs, ... }:
    let
      isLinux = pkgs.stdenv.hostPlatform.isLinux;
      linuxRuntimeLibs = pkgs.lib.optionals isLinux (
        with pkgs;
        [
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
        ]
      );
    in
    {
      _module.args.crychicRuntime = {
        inherit isLinux linuxRuntimeLibs;
        libPath = pkgs.lib.makeLibraryPath linuxRuntimeLibs;
      };
    };
}
