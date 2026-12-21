# ============================================================
#  cuntrubo - build / release entry point
#  Run `make` (or `make help`) for the target list.
#
#  KEEP THIS FILE PURE ASCII. GNU Make on Windows transcodes
#  non-ASCII text read from the makefile, so UTF-8 comments and
#  strings come out as mojibake in `make help`.
#  Check: LC_ALL=C grep -c '[^ -~	]' Makefile    # must be 0
# ============================================================

# --- Windows shell bootstrap (do not remove) -----------------------------
ifeq ($(OS),Windows_NT)
  sp       := $(subst ,, )
  GIT_ROOT := $(patsubst %/cmd,%,$(firstword $(filter %/cmd,$(subst ;, ,$(subst \,/,$(PATH))))))
  ifeq ($(wildcard $(GIT_ROOT)/usr/bin/sh.exe),)
    GIT_ROOT := $(firstword $(foreach d,C:/Program$(sp)Files/Git C:/Program$(sp)Files$(sp)(x86)/Git,\
                  $(if $(wildcard $(d)/usr/bin/sh.exe),$(d))))
  endif
  ifneq ($(GIT_ROOT),)
    PATH_SEP := $(if $(findstring ;,$(PATH)),;,:)
    SHELL    := $(GIT_ROOT)/usr/bin/sh.exe
    export PATH := $(GIT_ROOT)/usr/bin$(PATH_SEP)$(PATH)
  endif
endif

# ============================================================
#  CONFIG
# ============================================================
APP_ID  := cuntrubo
# Build tags live in wails.json ("build:tags"); pass -tags here only to override.
TAGS    ?=
WAILS   ?= wails

# Machine-local settings (gitignored), e.g. INSTALL_DIR := D:/App/Tools/cuntrubo
-include local.mk
INSTALL_DIR ?=

VER := $(strip $(file <VERSION))

PS ?= $(if $(wildcard C:/Program$(sp)Files/PowerShell/7/pwsh.exe),pwsh,powershell)

BUILD_ARGS   ?=
UPGRADE_ARGS ?=
BUMP_ARGS    ?=
RELEASE_ARGS ?=

# ============================================================
.DEFAULT_GOAL := help

.PHONY: help build run upgrade bump-version release verify clean

help:
	@echo "$(APP_ID) - available commands"
	@echo "$(if $(VER),  current version: $(VER),[warn] VERSION file missing)"
	@echo ""
	@echo "  make build         Build frontend + Go desktop app -> build/bin/$(APP_ID).exe"
	@echo "  make run           Run in Wails dev mode"
	@echo "  make upgrade       Bump patch version, build, then replace the local production exe"
	@echo "  make bump-version  Bump version only (VERSION + engine.go + wails.json)"
	@echo "  make release       Tag v<version> and push to GitHub (triggers CI release)"
	@echo "  make verify        Check VERSION / engine.go / wails.json agree"
	@echo "  make clean         Remove build output"
	@echo ""
	@echo "  make upgrade UPGRADE_ARGS=-DryRun    show what upgrade would do (version not bumped, no build)"
	@echo "  make upgrade BUMP_ARGS=\"-Part minor\"   choose version bump (default: patch)"
	@echo "  make bump-version BUMP_ARGS=\"-Set 0.1.0\"   set an exact version"
	@echo "  make release RELEASE_ARGS=-DryRun     preview the release tag/push"
	@echo "  make upgrade INSTALL_DIR=D:/path       override production install dir"
	@echo "  install dir: $(if $(INSTALL_DIR),$(INSTALL_DIR),auto-detect from running process / registry)"

build:
	@$(WAILS) build $(if $(TAGS),-tags "$(TAGS)",) $(BUILD_ARGS)

run:
	@$(WAILS) dev $(if $(TAGS),-tags "$(TAGS)",)

bump-version:
	@$(PS) -NoProfile -ExecutionPolicy Bypass -File scripts/bump-version.ps1 $(BUMP_ARGS)

# Bump the patch version (unless UPGRADE_ARGS contains -DryRun), build the
# desktop exe, then replace the local production install (backup + rollback).
upgrade:
	@$(PS) -NoProfile -ExecutionPolicy Bypass -File scripts/bump-version.ps1 $(BUMP_ARGS) $(if $(findstring DryRun,$(UPGRADE_ARGS)),-DryRun,)
ifneq ($(findstring DryRun,$(UPGRADE_ARGS)),)
	@echo "[upgrade] dry run: skipping build"
else
	@$(MAKE) build
endif
	@$(PS) -NoProfile -ExecutionPolicy Bypass -File scripts/upgrade.ps1 $(if $(INSTALL_DIR),-InstallDir "$(INSTALL_DIR)",) $(UPGRADE_ARGS)

verify:
	@$(PS) -NoProfile -ExecutionPolicy Bypass -File scripts/verify-version.ps1 $(BUMP_ARGS)

release:
	@$(PS) -NoProfile -ExecutionPolicy Bypass -File scripts/release.ps1 $(RELEASE_ARGS)

clean:
	@rm -rf build/bin frontend/dist
	@echo "[ok] cleaned build output"
