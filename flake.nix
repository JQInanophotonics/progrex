{
  description = "See what your coding agent is doing, live in a Rex pane";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.05";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          # go.mod requires go >= 1.27; the nixpkgs default is still 1.26, so
          # override the builder's go rather than the package's.
          progrex = (pkgs.buildGoModule.override { go = pkgs.go_1_27; }) {
            pname = "progrex";
            version = "0.1.9-unstable-${builtins.substring 0 8 self.lastModifiedDate}";
            src = self;
            vendorHash = "sha256-PDir8C1PUc69/6xkH9JlmQ84qpd8OuT/gdAWyHcqV+4=";
            meta = {
              description = "See what your coding agent is doing, live in a Rex pane";
              homepage = "https://github.com/JQInanophotonics/progrex";
              license = pkgs.lib.licenses.mit;
              mainProgram = "progrex";
            };
          };

          default = self.packages.${system}.progrex;
        }
      );
    };
}
