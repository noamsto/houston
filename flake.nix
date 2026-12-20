{
  description = "houston - mission control for AI coding agents in tmux";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    # Only the Go toolchain comes from here: tmux-remux needs go >= 1.26.7, newer
    # than the go in the pinned nixpkgs, and bumping all of nixpkgs would drag
    # in new golangci-lint rules and a nilaway that does not build with go 1.27.
    # Bump it on its own: `nix flake update nixpkgs-go`.
    nixpkgs-go.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-parts.url = "github:hercules-ci/flake-parts";
    git-hooks-nix.url = "github:cachix/git-hooks.nix";
    git-hooks-nix.inputs.nixpkgs.follows = "nixpkgs";
  };

  outputs = inputs@{ flake-parts, ... }:
    flake-parts.lib.mkFlake { inherit inputs; } {
      imports = [ inputs.git-hooks-nix.flakeModule ];

      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];

      perSystem = { config, pkgs, lib, system, ... }:
        let
          ui = pkgs.buildNpmPackage {
            pname = "houston-ui";
            version = "0.1.0";
            src = ./ui;
            npmDepsHash = "sha256-t4FEW2kPZBlSPjnDpmmb1GGR0YTzW1qzDbWKARIHrGs=";
            buildPhase = "npm run build";
            installPhase = "cp -r dist $out";
            dontNpmInstall = true;
          };
          go = inputs.nixpkgs-go.legacyPackages.${system}.go_1_26;
          buildGoModule = pkgs.buildGoModule.override { inherit go; };
        in {
          pre-commit.settings.package = pkgs.prek;

          pre-commit.settings.hooks = {
            golangci-lint.enable = true;

            eslint-frontend = {
              enable = true;
              name = "eslint (frontend)";
              entry = "bash -c 'cd ui && npx eslint .'";
              files = "^ui/.*\\.(ts|tsx)$";
              pass_filenames = false;
            };

            typecheck-frontend = {
              enable = true;
              name = "tsc (frontend)";
              entry = "bash -c 'cd ui && npx tsc -b'";
              files = "^ui/.*\\.(ts|tsx)$";
              pass_filenames = false;
            };
          };

          packages.default = buildGoModule {
            pname = "houston";
            version = "0.1.0";
            src = pkgs.lib.cleanSource ./.;
            vendorHash = "sha256-Dd0fRGuqGO0ngcKvjynIKGclO4DsVaFPU08mQYTYWEc=";

            # tmux/control_integration_test.go drives a real server;
            # server/repo_registry_test.go shells out to git;
            # server/dispatch_exec_test.go writes a fake dispatch with bash's
            # absolute path (the sandbox has no /usr/bin/env).
            nativeCheckInputs = [pkgs.tmux pkgs.git pkgs.bash];

            nativeBuildInputs = [pkgs.makeWrapper];

            # The UI announces an update by comparing this revision. A dirty or
            # git-less build has none and reports "dev", which never announces.
            ldflags = let
              rev = inputs.self.shortRev or "";
            in lib.optionals (rev != "") [
              "-X github.com/noamsto/houston/server.buildRevision=${rev}"
            ];

            preBuild = ''
              mkdir -p ui/dist
              cp -r ${ui}/* ui/dist/
            '';

            # houston shells out to git and tmux at runtime; --suffix lets
            # the user's own tmux/git win if already on PATH.
            postFixup = ''
              wrapProgram $out/bin/houston \
                --suffix PATH : ${pkgs.lib.makeBinPath [pkgs.git pkgs.tmux]}
            '';

            meta = with pkgs.lib; {
              description = "Mission control for AI coding agents in tmux";
              homepage = "https://github.com/noamsto/houston";
              license = licenses.mit;
            };
          };

          devShells.default = pkgs.mkShell {
            buildInputs = with pkgs; [
              go
              gopls
              gotools
              go-tools # staticcheck
              golangci-lint
              (nilaway.override { inherit buildGoModule; })
              air # hot reload
              just
              tmux
              python3 # tmux paste integration test composer
              nodejs
            ] ++ config.pre-commit.settings.enabledPackages;

            shellHook = ''
              ${config.pre-commit.shellHook}
              echo "houston dev shell"
            '';
          };
        };
    };
}
