# ATO browser discovery log

What browser runs learned about the ATO applications. Read before a run, add to it after. One dated line per fact; correct a line that turned out wrong.

## Where the application shows errors

- 2026-11-26 (owner): an error, local to the page or global, is shown as a modal that pops over the screen. Look for it after every action; do not judge only the element that was acted on.

- 2026-10-23 (VEA-74714, same pattern here): a step is not done while a modal waits for an answer. A message box that blocks a save reads as a silent failure when only the dialog under test is inspected.

## Which build is under test

- 2026-11-26 (from j-crew): everything runs on this machine, on `localhost`. Native ports: Toolsite `http://toolsite.localhost:5019`, Core `:5016`, AdminTool `:5014`, Taxation `:5012`, Recon `:44398`, TNA `:44399`. Never a `*.vismaonline.com`, stage or production url: it runs other code and proves nothing. First check of a run: the page host is `localhost` and one request in the network log hits the expected port.
- 2026-11-26 (from j-crew): the tester gets the url, the click path, the company and what fixed and still broken look like in its brief. It does not read source code; missing information is reported as `cannot reach`.

## Login and test data

- 2026-11-26 (from j-crew): the owner's Chrome session is already logged in on localhost; no credentials needed.

## Setup that fails and its fix

## Unreliable selectors and waits
