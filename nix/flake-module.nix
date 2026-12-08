{ lib, ... }:
{
  perSystem =
    {
      config,
      pkgs,
      distribution,
      ...
    }:
    {
      # Release builds, cross-compiled by Go.
      _module.args.distribution =
        lib.genAttrs
          [
            "x86_64-linux"
            "aarch64-linux"
            "x86_64-windows"
            "aarch64-windows"
            "aarch64-darwin"
          ]
          (
            crossSystem:
            (import pkgs.path {
              localSystem = pkgs.stdenv.buildPlatform;
              inherit crossSystem;
            }).callPackage
              ./unwrapped.nix
              { forDistribution = true; }
          );

      packages = {
        crychic-unwrapped = pkgs.callPackage ./unwrapped.nix { };
        crychic = pkgs.callPackage ./package.nix { inherit (config.packages) crychic-unwrapped; };
        default = config.packages.crychic;
        dist = pkgs.linkFarm "crychic-${config.packages.crychic-unwrapped.version}-dist" (
          lib.mapAttrsToList (_: unwrapped: unwrapped.release) distribution
        );
      }
      // lib.mapAttrs' (crossSystem: lib.nameValuePair "crychic-unwrapped-${crossSystem}") distribution
      // lib.concatMapAttrs (
        crossSystem: unwrapped:
        lib.optionalAttrs unwrapped.stdenv.hostPlatform.isDarwin {
          "crychic-app-${crossSystem}" = unwrapped.app;
          "crychic-dmg-${crossSystem}" = unwrapped.dmg;
        }
        // lib.optionalAttrs unwrapped.stdenv.hostPlatform.isLinux {
          "crychic-deb-${crossSystem}" = unwrapped.deb;
        }
      ) distribution;

      overlayAttrs = {
        inherit (config.packages) crychic;
      };
    };
}
