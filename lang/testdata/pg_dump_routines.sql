--
-- PostgreSQL database dump
--

\restrict nk7hsumM88PZqGFwoAcd78rXWoMqEPm8znH51KeqvCZ3g3swMfPdK8h6VEC2ALV

-- Dumped from database version 19.0
-- Dumped by pg_dump version 19.0

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: app; Type: SCHEMA; Schema: -; Owner: cadabra
--

CREATE SCHEMA app;


ALTER SCHEMA app OWNER TO cadabra;

--
-- Name: add(integer, integer); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.add(a integer, b integer DEFAULT 1) RETURNS integer
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    AS $$SELECT a + b$$;


ALTER FUNCTION app.add(a integer, b integer) OWNER TO cadabra;

--
-- Name: add(character varying, text[]); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.add(a character varying, VARIADIC rest text[]) RETURNS text
    LANGUAGE sql
    AS $$SELECT a || array_to_string(rest, ',')$$;


ALTER FUNCTION app.add(a character varying, VARIADIC rest text[]) OWNER TO cadabra;

--
-- Name: answer(); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.answer() RETURNS integer
    LANGUAGE sql IMMUTABLE
    RETURN 42;


ALTER FUNCTION app.answer() OWNER TO cadabra;

--
-- Name: cleanup(bigint, integer); Type: PROCEDURE; Schema: app; Owner: cadabra
--

CREATE PROCEDURE app.cleanup(INOUT removed bigint, IN keep integer DEFAULT 10)
    LANGUAGE plpgsql
    AS $$BEGIN removed := 0; END$$;


ALTER PROCEDURE app.cleanup(INOUT removed bigint, IN keep integer) OWNER TO cadabra;

SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: items; Type: TABLE; Schema: app; Owner: cadabra
--

CREATE TABLE app.items (
    id integer NOT NULL,
    email character varying(100),
    status text,
    updated_at timestamp with time zone
);


ALTER TABLE app.items OWNER TO cadabra;

--
-- Name: costly(); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.costly() RETURNS SETOF app.items
    LANGUAGE sql COST 500 ROWS 10
    AS $$SELECT * FROM app.items$$;


ALTER FUNCTION app.costly() OWNER TO cadabra;

--
-- Name: insert_item(); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.insert_item() RETURNS trigger
    LANGUAGE plpgsql
    AS $$BEGIN INSERT INTO app.items (email) VALUES (NEW.email); RETURN NEW; END$$;


ALTER FUNCTION app.insert_item() OWNER TO cadabra;

--
-- Name: outs(); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.outs(OUT q integer, OUT r text) RETURNS record
    LANGUAGE sql
    AS $$SELECT 1, 'a'$$;


ALTER FUNCTION app.outs(OUT q integer, OUT r text) OWNER TO cadabra;

--
-- Name: pairs(double precision, timestamp with time zone); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.pairs(double precision, timestamp with time zone) RETURNS TABLE(x integer, y character varying)
    LANGUAGE sql
    AS $$SELECT 1, 'x'::varchar$$;


ALTER FUNCTION app.pairs(double precision, timestamp with time zone) OWNER TO cadabra;

--
-- Name: secure(); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.secure() RETURNS bigint
    LANGUAGE sql STABLE SECURITY DEFINER LEAKPROOF
    SET search_path TO '$user', 'app', 'pg_temp'
    SET work_mem TO '64MB'
    AS $$SELECT count(*) FROM app.items$$;


ALTER FUNCTION app.secure() OWNER TO cadabra;

--
-- Name: touch(); Type: FUNCTION; Schema: app; Owner: cadabra
--

CREATE FUNCTION app.touch() RETURNS trigger
    LANGUAGE plpgsql
    AS $_$
BEGIN
  -- it's "quoted"; $$ ${x} %{y}
  NEW.updated_at := now();
  RETURN NEW;
END;
$_$;


ALTER FUNCTION app.touch() OWNER TO cadabra;

--
-- Name: item_emails; Type: VIEW; Schema: app; Owner: cadabra
--

CREATE VIEW app.item_emails AS
 SELECT id,
    email
   FROM app.items;


ALTER VIEW app.item_emails OWNER TO cadabra;

--
-- Name: items_id_seq; Type: SEQUENCE; Schema: app; Owner: cadabra
--

CREATE SEQUENCE app.items_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


ALTER SEQUENCE app.items_id_seq OWNER TO cadabra;

--
-- Name: items_id_seq; Type: SEQUENCE OWNED BY; Schema: app; Owner: cadabra
--

ALTER SEQUENCE app.items_id_seq OWNED BY app.items.id;


--
-- Name: items id; Type: DEFAULT; Schema: app; Owner: cadabra
--

ALTER TABLE ONLY app.items ALTER COLUMN id SET DEFAULT nextval('app.items_id_seq'::regclass);


--
-- Name: items items_pkey; Type: CONSTRAINT; Schema: app; Owner: cadabra
--

ALTER TABLE ONLY app.items
    ADD CONSTRAINT items_pkey PRIMARY KEY (id);


--
-- Name: item_emails emails_insert; Type: TRIGGER; Schema: app; Owner: cadabra
--

CREATE TRIGGER emails_insert INSTEAD OF INSERT ON app.item_emails FOR EACH ROW EXECUTE FUNCTION app.insert_item();


--
-- Name: items items_deleted; Type: TRIGGER; Schema: app; Owner: cadabra
--

CREATE TRIGGER items_deleted AFTER DELETE ON app.items REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION app.touch();


--
-- Name: items items_status; Type: TRIGGER; Schema: app; Owner: cadabra
--

CREATE TRIGGER items_status BEFORE UPDATE ON app.items FOR EACH ROW WHEN ((old.status IS DISTINCT FROM new.status)) EXECUTE FUNCTION app.touch();


--
-- Name: items items_touch; Type: TRIGGER; Schema: app; Owner: cadabra
--

CREATE TRIGGER items_touch BEFORE INSERT OR UPDATE OF email, status ON app.items FOR EACH ROW WHEN ((new.email IS NOT NULL)) EXECUTE FUNCTION app.touch('it''s', 'x');


--
-- PostgreSQL database dump complete
--

\unrestrict nk7hsumM88PZqGFwoAcd78rXWoMqEPm8znH51KeqvCZ3g3swMfPdK8h6VEC2ALV

