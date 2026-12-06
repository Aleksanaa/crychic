{
  description = "Crychic — Matrix client";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };

        goPkg = pkgs.go;

        isLinux = pkgs.stdenv.hostPlatform.isLinux;

        linuxRuntimeLibs = pkgs.lib.optionals isLinux (with pkgs; [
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
        ]);

        runtimeLibPath = pkgs.lib.makeLibraryPath linuxRuntimeLibs;
      in
      {
        devShells.default = pkgs.mkShell {
          packages = with pkgs; [
            goPkg
            gopls
            gotools
            golangci-lint
            pkg-config
            git
          ] ++ linuxRuntimeLibs;

          CGO_ENABLED = "0";
          GOTOOLCHAIN = "auto";

          shellHook = pkgs.lib.optionalString isLinux ''
            export LD_LIBRARY_PATH="${runtimeLibPath}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          '';
        };

        packages.default = pkgs.buildGoModule {
          pname = "crychic";
          version = "0.1.0";
          src = pkgs.lib.cleanSourceWith {
            src = ./.;
            filter = path: type:
              let base = baseNameOf path; in
              !(base == "refs" || base == "draft" || base == ".direnv" || base == "result" || (base == "crychic" && type == "regular"));
          };

          vendorHash = "sha256-hxNDyqPREIktM89xtbi9ovO2TzSd//JC30PSQtt5joM=";

          subPackages = [ "cmd/crychic" ];
          tags = [ "goolm" "sqlite_fts5" ];
          env.CGO_ENABLED = "0";

          nativeBuildInputs = pkgs.lib.optionals isLinux [
            pkgs.makeWrapper
          ];

          postInstall = pkgs.lib.optionalString isLinux ''
            wrapProgram $out/bin/crychic \
              --prefix LD_LIBRARY_PATH : "${runtimeLibPath}"
          '';

          meta = with pkgs.lib; {
            description = "Crychic Matrix client";
            license = licenses.agpl3Plus;
            mainProgram = "crychic";
          };
        };
      });
}
