-- Polymorphic covers can point directly at a book or edition without a
-- foreign key. Take the same parent lock as an FK check so a concurrent
-- purge either sees the committed attachment or wins and rejects the write.
CREATE FUNCTION lock_cover_attachment_target() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.entity_type = 'book' THEN
        PERFORM id FROM books WHERE id = NEW.entity_id FOR KEY SHARE;
    ELSIF NEW.entity_type = 'edition' THEN
        PERFORM id FROM book_editions WHERE id = NEW.entity_id FOR KEY SHARE;
    ELSE
        RETURN NEW;
    END IF;
    IF NOT FOUND THEN
        RAISE foreign_key_violation USING MESSAGE = 'cover attachment target does not exist';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER cover_attachment_target_lock
    BEFORE INSERT OR UPDATE OF entity_type, entity_id ON cover_images
    FOR EACH ROW EXECUTE FUNCTION lock_cover_attachment_target();
