CREATE TABLE file_categories (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    normalized_name TEXT NOT NULL,
    UNIQUE (owner_id, normalized_name)
);

CREATE TABLE file_category_items (
    category_id TEXT NOT NULL REFERENCES file_categories(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    PRIMARY KEY (category_id, node_id)
);
CREATE INDEX idx_file_category_items_node ON file_category_items(node_id, category_id);
