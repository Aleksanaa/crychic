{
  perSystem =
    { config, pkgs, ... }:
    {
      packages = {
        crychic = pkgs.callPackage ./package.nix { };
        default = config.packages.crychic;
      };

      overlayAttrs = {
        inherit (config.packages) crychic;
      };
    };
}
