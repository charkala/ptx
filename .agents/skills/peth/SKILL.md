---
name: peth
description: Web3 browser automation CLI - wallet management, chain switching, transaction signing, and dApp interactions via Pinchtab
version: 0.2.1
tools:
  - peth
---

# peth: web3 browser automation

## What peth does

peth is a Go CLI on top of Pinchtab. `peth start` launches Pinchtab with a small Chrome extension that gives every page an EIP-1193 provider, announced through EIP-6963 as "peth". Keys stay on disk. Read-only RPC calls go straight to the chain. Anything that needs a key waits in the page until you run `peth dapp approve`.

EVM chains only: Ethereum, Optimism, Polygon, Arbitrum, Base, Avalanche, BSC, zkSync, Linea, Sepolia and other testnets, and a local Anvil/Hardhat chain (`hardhat`, ID 31337).

## Commands

### Browser (Pinchtab passthrough)
- `peth nav <url>`: navigate, then expose the active wallet and chain to the page
- `peth snap`: accessibility snapshot; use it to find refs like `e12`
- `peth click <ref>`, `peth fill <ref> <text>`, `peth type <ref> <text>`, `peth press <key>`
- `peth eval <expression>`, `peth text`, `peth screenshot`, `peth health`
- Any command peth doesn't know goes to `pinchtab` unchanged

### Wallet
- `peth wallet create <name>`: random key
- `peth wallet import <name> <key|mnemonic>`: hex key or BIP-39 phrase (m/44'/60'/0'/0/0)
- `peth wallet list`
- `peth wallet use <name>`: set the active wallet
- `peth wallet sign <name> <message>`: EIP-191 personal_sign; `0x...` is read as hex

Commands that decrypt a key read the password from `PETH_PASSWORD`, or prompt on a terminal. Agents should set `PETH_PASSWORD`.

### Chain
- `peth chain list`
- `peth chain switch <name|id>`: also emits chainChanged in an open dApp
- `peth chain add --name <name> --rpc <url> --chain-id <id>`

### Transactions
- `peth tx send --to <addr> --value <eth> [--gas-strategy fast|normal|slow] [--dry-run]`
- `peth token approve --token <addr> --spender <addr> --amount <n> [--chain <name>] [--gas-strategy s]`

### dApps
- `peth dapp connect [--ref <ref>] [--timeout 15s] [--sign-wait 5s]`: clicks the connect button (or `--ref`), picks peth in the wallet modal, signs a sign-in (SIWE) message if one follows
- `peth dapp pending`: list requests waiting for the wallet (id, method, origin, params)
- `peth dapp approve [--timeout 30s] [--max-fee <eth>]`: sign and answer pending requests (personal_sign, eth_signTypedData_v4, eth_sendTransaction, wallet_switchEthereumChain). `--max-fee` rejects transactions whose gas limit times max fee is over the cap
- `peth dapp approve --reject`: reject them (code 4001)
- `peth wait --event "<Signature(types)>" --contract <addr> [--timeout 30s] [--chain <name>]`: wait for a contract event, e.g. `Transfer(address,address,uint256)`

### Assertions (exit 1 on failure)
- `peth assert balance <addr> --gte <eth>`
- `peth assert tx <hash> --status success|failed`
- `peth assert chain --id <id>`

### Scripts
- `peth run <script.yaml>`: each step runs the matching peth command

### Lifecycle
- `peth start [--headless] [--port 9867]`: writes the extension to `~/.peth/extension`, sets Pinchtab's `security.allowEvaluate`, starts `pinchtab server`
- `peth stop`
- `peth update`: self-update, checked against the release's checksums.txt

### Dev chain
- `peth devchain start [--tool anvil|hardhat] [--port 8545]`
- `peth devchain snapshot`, `peth devchain revert <id>`
- `peth devchain fund <addr> <eth>`
- `peth devchain stop`

## Workflows

### Connect and swap
```bash
export PETH_PASSWORD=...
peth start --headless
peth wallet import trader "seed phrase here..."
peth wallet use trader
peth chain switch optimism
peth nav https://app.example.xyz
peth dapp connect
peth snap                     # find the amount field and swap button refs
peth fill e12 "1.0"
peth click e15
peth dapp pending             # check what the dApp asked for
peth dapp approve --max-fee 0.01
peth assert tx $TX_HASH --status success
```

### Local chain
```bash
peth devchain start --tool anvil
peth wallet import dev 0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80   # anvil account 0
peth wallet use dev
peth chain switch hardhat
peth tx send --to 0x70997970C51812dc3A010C7d01b50e0d17dc79C8 --value 1
peth assert balance 0x70997970C51812dc3A010C7d01b50e0d17dc79C8 --gte 10001
peth devchain stop
```

### Script
```yaml
name: swap
steps:
  - nav: https://app.example.xyz
  - connect-wallet:        # peth dapp connect
  - chain: optimism        # peth chain switch optimism
  - fill:
      ref: e12
      text: "1.0"
  - click: e15
  - approve-tx:            # peth dapp approve --max-fee 0.01
      max-gas: "0.01"
  - assert:
      type: tx
      hash: "0x..."
      status: success
```

## Gotchas

- Run `peth start` before browser commands. If `nav` prints "wallet not exposed to the page", the extension didn't load.
- The page sees no account until a wallet is active (`peth wallet use`).
- `dapp approve` errors if nothing is pending within `--timeout`.
- `wallet_addEthereumChain` only switches to chains peth already knows. Add the chain with `peth chain add` first.

## Requirements

- Pinchtab v0.15 or later on `PATH`
- For devchain: `anvil` (Foundry) or Hardhat
