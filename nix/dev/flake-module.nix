{ inputs, ... }:
{
  imports = [
    inputs.treefmt-nix.flakeModule
    inputs.git-hooks.flakeModule
  ];

  perSystem =
    { config, pkgs, ... }:
    let
      inherit (config.packages) crychic;
    in
    {
      treefmt = {
        projectRootFile = "flake.nix";
        programs = {
          nixfmt.enable = true;
          gofmt.enable = true;
        };
        settings.global.excludes = [
          "refs/**"
          "draft/**"
          ".direnv/**"
          "result/**"
          "flake.lock"
        ];
      };

      checks.go = config.packages.crychic-unwrapped.overrideAttrs (finalAttrs: {
        pname = "crychic-go-check";
        # Reuse crychic-unwrapped's FOD so Nix does not re-vendor under a new name.
        inherit (config.packages.crychic-unwrapped) goModules;
        # Run vet and tests directly instead of compiling cmd/crychic first.
        dontBuild = true;
        doCheck = true;
        checkPhase = ''
          runHook preCheck
          export HOME="$TMPDIR"
          export GOFLAGS="''${GOFLAGS//-trimpath/}"
          go vet -tags "${pkgs.lib.concatStringsSep "," finalAttrs.tags}" ./...
          go test -tags "${pkgs.lib.concatStringsSep "," finalAttrs.tags}" ./...
          runHook postCheck
        '';
        installPhase = ''
          runHook preInstall
          touch $out
          runHook postInstall
        '';
        dontFixup = true;
      });

      pre-commit.settings.hooks.treefmt = {
        enable = true;
        package = config.treefmt.build.wrapper;
      };

      devShells.default = pkgs.mkShell {
        packages =
          with pkgs;
          [
            go
            gopls
            gotools
            golangci-lint
            pkg-config
            git
            config.treefmt.build.wrapper
          ]
          ++ crychic.runtimeLibs
          ++ pkgs.lib.optionals pkgs.stdenv.hostPlatform.isLinux [ (pkgs.callPackage ./debug.nix { }) ]
          ++ config.pre-commit.settings.enabledPackages;

        CGO_ENABLED = "0";
        GOTOOLCHAIN = "auto";

        shellHook = ''
          ${config.pre-commit.installationScript}
        ''
        + pkgs.lib.optionalString pkgs.stdenv.hostPlatform.isLinux ''
          export LD_LIBRARY_PATH="${pkgs.lib.makeLibraryPath crychic.runtimeLibs}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          export GST_PLUGIN_SYSTEM_PATH_1_0="${
            pkgs.lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" crychic.gstPlugins
          }''${GST_PLUGIN_SYSTEM_PATH_1_0:+:$GST_PLUGIN_SYSTEM_PATH_1_0}"
          export XDG_DATA_DIRS="${crychic.glycinDataPath}:${crychic.gsettingsPath}''${XDG_DATA_DIRS:+:$XDG_DATA_DIRS}"
        '';
      };
    };
}
