{ ... }:
{
  perSystem =
    {
      config,
      pkgs,
      crychicRuntime,
      ...
    }:
    {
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
          ++ crychicRuntime.linuxRuntimeLibs
          ++ config.pre-commit.settings.enabledPackages;

        CGO_ENABLED = "0";
        GOTOOLCHAIN = "auto";

        shellHook = ''
          ${config.pre-commit.installationScript}
        ''
        + pkgs.lib.optionalString crychicRuntime.isLinux ''
          export LD_LIBRARY_PATH="${crychicRuntime.libPath}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
        '';
      };
    };
}
