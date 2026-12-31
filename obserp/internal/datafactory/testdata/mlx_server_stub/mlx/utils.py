def tree_flatten(tree, prefix=""):
    out = []
    for k, v in tree.items():
        key = f"{prefix}.{k}" if prefix else k
        out += tree_flatten(v, key) if isinstance(v, dict) else [(key, v)]
    return out


def tree_unflatten(items):
    root = {}
    for key, value in items:
        node, (*parents, leaf) = root, key.split(".")
        for p in parents:
            node = node.setdefault(p, {})
        node[leaf] = value
    return root
