package inspect

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

const keyVariable = "INFURA_API_KEY"

var networks = map[string]struct {
	chainID uint64
	host    string
}{
	"ethereum":  {1, "mainnet"},
	"base":      {8453, "base-mainnet"},
	"arbitrum":  {42161, "arbitrum-mainnet"},
	"optimism":  {10, "optimism-mainnet"},
	"polygon":   {137, "polygon-mainnet"},
	"avalanche": {43114, "avalanche-mainnet"},
	"bsc":       {56, "bsc-mainnet"},
	"linea":     {59144, "linea-mainnet"},
	"sepolia":   {11155111, "sepolia"},
}

func networkName(chainID uint64) string {
	for name, n := range networks {
		if n.chainID == chainID {
			return name
		}
	}
	return strconv.FormatUint(chainID, 10)
}

func infura(host, key string) string { return "https://" + host + ".infura.io/v3/" + key }

// endpoint finds the node of a network: the key from the environment, then what setup saved
func endpoint(network string) (url string, chainID uint64, err error) {
	n, known := networks[network]
	if !known {
		if n.chainID, err = strconv.ParseUint(network, 10, 64); err != nil {
			var names []string
			for name := range networks {
				names = append(names, name)
			}
			slices.Sort(names)
			return "", 0, badUsage("--network must be a chain ID or one of: %s", strings.Join(names, ", "))
		}
		n.host = networks[networkName(n.chainID)].host
	}
	key := strings.TrimSpace(os.Getenv(keyVariable))
	if key != "" && !keyForm.MatchString(key) {
		return "", 0, badUsage("%s must hold only the key", keyVariable)
	}
	if key == "" || n.host == "" {
		saved, err := loadSettings()
		if err != nil {
			return "", 0, err
		}
		if url := saved.Nodes[n.chainID]; url != "" {
			return url, n.chainID, nil
		}
		key = saved.InfuraKey
	}
	if n.host == "" {
		return "", 0, badUsage("no node is saved for chain %d; run rwa setup with its address", n.chainID)
	}
	if key == "" {
		return "", 0, badUsage("no node is saved for %s; run rwa setup first", network)
	}
	return infura(n.host, key), n.chainID, nil
}

// ChainID finds a network by name or number. The number is 0 when the name is unknown.
func ChainID(network string) uint64 {
	if n, ok := networks[network]; ok {
		return n.chainID
	}
	id, _ := strconv.ParseUint(network, 10, 64)
	return id
}

// Name is the name of a network, or its number
func Name(chainID uint64) string { return networkName(chainID) }

// Saved lists the nodes that rwa setup and INFURA_API_KEY give, by chain ID
func Saved() (map[uint64]string, error) {
	saved, err := loadSettings()
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(os.Getenv(keyVariable))
	if key != "" && !keyForm.MatchString(key) {
		return nil, badUsage("%s must hold only the key", keyVariable)
	}
	nodes := map[uint64]string{}
	for id, url := range saved.Nodes {
		nodes[id] = url
	}
	for _, n := range networks {
		switch {
		case key != "":
			nodes[n.chainID] = infura(n.host, key)
		case nodes[n.chainID] == "" && saved.InfuraKey != "":
			nodes[n.chainID] = infura(n.host, saved.InfuraKey)
		}
	}
	return nodes, nil
}
