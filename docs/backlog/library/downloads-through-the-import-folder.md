# Own library: downloads from another server through the import folder

**Status:** open, noted 2026-12-30, wanted for later. Nothing is built, the
details below are a proposal.

Songs downloaded from a linked server go straight into the library with the
tags they had there, and nothing checks them afterwards. With an import folder
mounted they could go there instead, and be tagged and named before they are
in the library.

- Albums and artists by default, with a choice in the download dialog. Single
  songs stay as they are: the import is made for albums.
- Without an import folder nothing changes.
- A download leaves out what the library has. It then has to know what still
  waits in the import folder too, or it is fetched twice.
- Every album has to be confirmed there. That goes well with importing clear
  albums by itself, which is planned ([plans/tagging.md](../../plans/tagging.md)).
