{
  description = "Development inputs for Crychic, loaded into the dev partition of the root flake";

  inputs = {
    # Both flake modules take nixpkgs from the perSystem `pkgs` of the root flake.
    treefmt-nix = {
      url = "github:numtide/treefmt-nix";
      inputs.nixpkgs.follows = "";
    };
    git-hooks = {
      url = "github:cachix/git-hooks.nix";
      inputs.nixpkgs.follows = "";
      inputs.flake-compat.follows = "";
    };
  };

  outputs = _: { };
}
