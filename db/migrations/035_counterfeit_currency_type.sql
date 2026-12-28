-- +goose Up
-- Moeda falsa (Código Penal, art. 289): making, altering, keeping or passing counterfeit notes or coins. ISP-RJ's
-- classification, which the types follow (migration 003), has no category for it, a federal crime, so it is grouped
-- with the other types outside that classification. Asked for by trackid-pf, whose laboratory examines the seized
-- notes for prints: before it, such an occurrence had to be UNDETERMINED.
INSERT INTO occurrence_types (code, case_type, grp) VALUES ('COUNTERFEIT_CURRENCY', 'CRIMINAL', 'OTHER');

-- +goose Down
-- Fails while an occurrence is of this type: reclassify it first.
DELETE FROM occurrence_types WHERE code = 'COUNTERFEIT_CURRENCY';
